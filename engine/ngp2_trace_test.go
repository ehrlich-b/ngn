package engine

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type v4Trace struct {
	Case, STM, Bucket        int
	FEN                      string
	PS, PP, T                [2][]int
	A                        [2][]int32
	S                        [2]int64
	Pair                     [2][]int
	X, L1, Dual, Shifted, L2 []int
	L2Raw                    []int `json:"l2_raw"`
	L3, Skip, U, D           int64
	Raw, Production          int
}

func v4Match[T int | byte | int32 | int64, U int | byte | int32 | int64](t *testing.T, c *v4Trace, stage string, side int, got []T, want []U) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("case %d %s %s side=%d length %d vs %d", c.Case, c.FEN, stage, side, len(got), len(want))
	}
	for i, v := range got {
		if int64(v) != int64(want[i]) {
			t.Fatalf("case %d %s %s side=%d lane=%d got=%d want=%d", c.Case, c.FEN, stage, side, i, v, want[i])
		}
	}
}

func (c *v4Trace) scalar(t *testing.T, n *NGNN1Network, pos *Position, capture *contactCapture) {
	t.Helper()
	if c.Bucket != n.bucket(pos) || (pos.Turn() == Black) != (c.STM == 1) {
		t.Fatal(c.Case, c.FEN, "bucket/turn")
	}
	rows := capture.bags(pos)
	full := make([]int32, 2*n.hidden)
	n.refresh(pos, full)
	fullThreats(n, pos, n.fileThreats(), full)
	var psqt [2]int64
	var pair [2][]byte
	for p, color := range []Color{White, Black} {
		context := n.kingContext(pos, color)
		var ps, pp []int
		for sq, piece := range pos.Board.mailbox {
			if validPiece(piece) {
				row := context.feature(ngnn1Feature(piece, Square(sq), color))
				ps = append(ps, row)
				psqt[p] += int64(n.ngp2.psqt[row][c.Bucket])
			}
		}
		pp3wideBoardPawns(&pos.Board).visit(pp3widePawnRanks, p, context.mirror, func(row int) { pp = append(pp, row) })
		slices.Sort(ps)
		slices.Sort(pp)
		slices.Sort(rows[p])
		v4Match(t, c, "PS", p, ps, c.PS[p])
		v4Match(t, c, "PP", p, pp, c.PP[p])
		v4Match(t, c, "T", p, rows[p], c.T[p])
		acc := full[p*n.hidden:][:n.hidden]
		v4Match(t, c, "A", p, acc, c.A[p])
		half := n.hidden / 2
		pair[p] = make([]byte, half)
		pairedActivateGo(pair[p], acc[:half], acc[half:])
		v4Match(t, c, "pair", p, pair[p], c.Pair[p])
	}
	v4Match(t, c, "S", -1, psqt[:], c.S[:])
	x := append(pair[c.STM], pair[1-c.STM]...)
	v4Match(t, c, "stm", -1, x, c.X)
	h := &n.ngp2.heads[c.Bucket]
	l1, l2 := h.l1Bias, h.l2Bias
	ngp2PackedDot(l1[:], x, h.l1Weight)
	v4Match(t, c, "L1", -1, l1[:], c.L1)
	var dual [32]byte
	for i, raw := range l1[:15] {
		v := min(int32(8128), max(0, raw))
		dual[i] = byte(v * v >> 19)
		dual[i+16] = byte(v >> 6)
	}
	v4Match(t, c, "dual", -1, dual[:], c.Dual)
	ngp2PackedDot(l2[:], dual[:], h.l2Weight[:])
	v4Match(t, c, "L2 raw", -1, l2[:], c.L2Raw)
	for i := range l2 {
		l2[i] >>= 6
	}
	v4Match(t, c, "shifted", -1, l2[:], c.Shifted)
	l3 := int64(h.outputBias)
	for i := range l2 {
		l2[i] = max(0, min(127, l2[i]))
		l3 += int64(l2[i]) * int64(h.outputWeight[i])
	}
	v4Match(t, c, "L2", -1, l2[:], c.L2)
	skip := int64(l1[15]) * int64(h.skipWeight) >> 12
	u, d := ngp2HeadGo(h, x, nil), (psqt[c.STM]-psqt[1-c.STM])/2
	v4Match(t, c, "L3/skip/U/D/sum/raw/production", -1,
		[]int64{l3, skip, u, d, l3 + skip, int64(ngp2RawScore(u, 2*d)), int64(ngp2BlendScore(u, d))},
		[]int64{c.L3, c.Skip, c.U, c.D, c.U, int64(c.Raw), int64(c.Production)})
}

// The rig-only instrumented build registers an AVX2 stage reader.
var v4NativeAudit func(*testing.T, *v4Trace, *ngnn1State)

func (c *v4Trace) worker(t *testing.T, e *workerEvaluator, pos *Position) {
	t.Helper()
	if err := e.Reset(pos); err != nil {
		t.Fatal(err)
	}
	s := e.nnue
	n := s.network
	acc := s.at(0)
	tag := fmt.Sprintf("compact=%v ", s.compactInput())
	for p := 0; p < 2; p++ {
		v4Match(t, c, tag+"A", p, acc[p*n.hidden:][:n.hidden], c.A[p])
		if int64(s.psqtStack[0][p][c.Bucket]) != c.S[p] {
			t.Fatal(c.Case, c.FEN, tag, "S", p)
		}
	}
	off, other := c.STM*n.hidden, (1-c.STM)*n.hidden
	h := &n.ngp2.heads[c.Bucket]
	var linear [15]byte
	var u int64
	if s.compactInput() {
		words := s.frames[0].compact
		u = ngp2PositionalCompact(h, words[off:][:n.hidden], words[other:][:n.hidden], &linear)
	} else {
		u = ngp2Positional(h, acc[off:][:n.hidden], acc[other:][:n.hidden], &linear)
	}
	v4Match(t, c, tag+"linear", -1, linear[:], c.Dual[16:31])
	if u != c.U || s.evaluateNGP2Position(0, pos, false) != c.Raw || s.evaluateNGP2Position(0, pos, true) != c.Production {
		t.Fatal(c.Case, c.FEN, tag, "U/raw/blend", u, c.U, c.Raw, c.Production)
	}
	if v4NativeAudit != nil {
		v4NativeAudit(t, c, s)
	}
}

// First 1,274 distinct prefix boards from the card 2.3 receipt, then the
// directed cases from trainer/tests/test_t50416_decode.py in fixture order.
const v4PanelSHA256 = "241d1a83096f459e179be6fc5d63f13951b79f3f60157b95f14fa1ab30a1fbee"

func v4TraceFENs(t *testing.T, root string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "panel.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if digest := fmt.Sprintf("%x", sha256.Sum256(data)); digest != v4PanelSHA256 {
		t.Fatalf("unexpected card 2.3 panel SHA256 %s", digest)
	}
	boards := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(boards) != 1274 {
		t.Fatalf("panel has %d boards", len(boards))
	}
	boards = append(boards,
		"7k/8/8/8/8/1n6/P7/3K4", "8/8/8/8/8/1k6/P7/3K4",
		"7k/8/8/8/8/1n6/P7/4K3", "3k4/8/8/r7/8/8/R7/3K4",
		"3k4/8/8/8/8/1p6/P7/3K4", "3k4/8/8/8/8/1N6/P7/3K4",
		"8/8/n7/8/8/k7/8/R2K4", "4k3/8/n7/8/8/q7/8/R2K4",
		"3k4/8/8/8/8/8/R6r/3K4", "4k3/8/8/8/8/8/R6r/4K3",
		"4k3/8/8/8/8/8/8/4K3", "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR",
		"3r3k/8/8/8/4R3/P7/P2N4/3K4", "3k4/8/3P4/R6n/8/8/8/3K4",
		"2k2n2/8/8/8/8/8/8/5RK1", "3k3Q/7r/6n1/8/8/8/8/3K4",
	)
	fens := make([]string, 0, 2*len(boards))
	for _, board := range boards {
		fens = append(fens, board+" w - - 0 1", board+" b - - 0 1")
	}
	return fens
}

func (c *v4Trace) checkIdentity(index int, fens []string) error {
	if index >= len(fens) || c.Case != index || c.STM != index%2 {
		return fmt.Errorf("unexpected case %d turn %d at index %d", c.Case, c.STM, index)
	}
	if c.FEN != fens[index] {
		return fmt.Errorf("case %d FEN %q, want %q", index, c.FEN, fens[index])
	}
	return nil
}

func TestT50416TracePanel(t *testing.T) {
	fens := v4TraceFENs(t, v4Dir(t))
	if len(fens) != 2580 {
		t.Fatal("fixture count", len(fens))
	}
	// Substitute both turns of another board without changing case or STM.
	for _, i := range []int{0, 1, 2548, 2549} {
		c := v4Trace{Case: i, STM: i % 2, FEN: fens[i+2]}
		if c.checkIdentity(i, fens) == nil {
			t.Fatal("accepted substituted board", i)
		}
	}
}

func TestT50416TraceContribution(t *testing.T) {
	root := v4Dir(t)
	pos, err := ParseFEN(signedBoard + " w - - 0 1")
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []int{768, 512} {
		for _, suffix := range []string{"", "-zero"} {
			n, err := LoadNGNN1(filepath.Join(root, fmt.Sprintf("h%d%s.nnue", h, suffix)))
			if err != nil || n.hidden != h || n.fileThreats() == nil {
				t.Fatalf("H%d%s: %v", h, suffix, err)
			}
			base := make([]int32, 2*h)
			n.refresh(pos, base)
			want := [2]int32{8, -8}
			if suffix == "-zero" {
				want = [2]int32{}
			}
			for _, wide := range []bool{false, true} {
				e := v4Worker(t, n, wide)
				if err := e.Reset(pos); err != nil {
					t.Fatal(err)
				}
				a := e.nnue.at(0)
				delta := [2]int32{a[0] - base[0], a[h] - base[h]}
				if delta != want {
					t.Fatalf("H%d%s wide=%t lane 0 T=%v, want %v", h, suffix, wide, delta, want)
				}
				t.Logf("H%d%s wide=%t lane 0 T=%v", h, suffix, wide, delta)
			}
		}
	}
}

func TestT50416Traces(t *testing.T) {
	root := v4Dir(t)
	fens := v4TraceFENs(t, root)
	if os.Getenv("T50416_AUDIT") == "1" && (v4NativeAudit == nil || !pp3wideThreatAVX2 || !ngnn7HasAVX2 || ngnn16UseAVX512) {
		t.Fatal("AVX2 register trace unavailable")
	}
	capture := newContactCapture()
	for _, h := range []int{768, 512} {
		stem := filepath.Join(root, fmt.Sprintf("h%d", h))
		n, err := LoadNGNN1(stem + ".nnue")
		if err != nil || n.hidden != h || n.fileThreats() == nil || !n.compactInput {
			t.Fatalf("H%d: %v", h, err)
		}
		data, err := os.ReadFile(stem + ".nnue")
		size := map[int]int{768: 60382628, 512: 40389540}[h]
		if err != nil || len(data) != size {
			t.Fatal("size", err)
		}
		offset := 96 + 13777*h*2
		if w := n.fileThreats().weights; w[168*h] != 8 || w[25291*h] != -8 {
			t.Fatalf("H%d missing signed T probes", h)
		}
		for i, v := range n.fileThreats().weights {
			if v != int8(data[offset+i]) {
				t.Fatal(h, "T offset", i)
			}
		}
		var manifest struct {
			Cases  int
			SHA256 map[string]string
			Proof  struct {
				Margins [][]int64
				Margin  int64
				Bucket  int `json:"worst_bucket"`
				Lane    int `json:"worst_lane"`
			}
		}
		meta, err := os.ReadFile(stem + ".manifest.json")
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(meta, &manifest); err != nil {
			t.Fatal(err)
		}
		if manifest.SHA256[filepath.Base(stem)+".nnue"] != fmt.Sprintf("%x", sha256.Sum256(data)) {
			t.Fatal("net digest")
		}
		if manifest.SHA256["panel.txt"] != v4PanelSHA256 {
			t.Fatal("manifest panel digest", h)
		}
		proof := n.ngp2.proof
		if proof.margin != manifest.Proof.Margin || proof.bucket != manifest.Proof.Bucket || proof.lane != manifest.Proof.Lane || len(manifest.Proof.Margins) != 16 {
			t.Fatal("proof minimum", h)
		}
		for i, margins := range proof.margins {
			if !slices.Equal(margins, manifest.Proof.Margins[i]) {
				t.Fatal("proof", h, i)
			}
		}
		compact, wide := v4Worker(t, n, false), v4Worker(t, n, true)
		f, err := os.Open(stem + ".jsonl")
		if err != nil {
			t.Fatal(err)
		}
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 65536), 1024*1024)
		count := 0
		for scanner.Scan() {
			var c v4Trace
			if err := json.Unmarshal(scanner.Bytes(), &c); err != nil {
				t.Fatal(err)
			}
			if err := c.checkIdentity(count, fens); err != nil {
				t.Fatal(err)
			}
			pos, err := ParseFEN(c.FEN)
			if err != nil {
				t.Fatal(err)
			}
			c.scalar(t, n, pos, capture)
			c.worker(t, compact, pos)
			c.worker(t, wide, pos)
			count++
		}
		if err := scanner.Err(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		if count != manifest.Cases || count != len(fens) {
			t.Fatal("trace count", count, manifest.Cases, len(fens))
		}
		for _, e := range []*workerEvaluator{compact, wide} {
			want := make([]int32, 2*h)
			check := func(pos *Position) { checkPP3WideThreatAccumulator(t, e, pos, want) }
			pp3wideThreatWalk(t, e, "4k3/1p1p4/8/4P3/8/8/P4Ppp/R3K3 w Q - 0 1", []string{"e1c1", "d7d5", "e5d6", "h2h1q"}, check)
			pp3wideThreatWalk(t, e, signedBoard+" w - - 0 1", []string{"null", "null", "d1e1"}, check)
			pp3wideThreatWalk(t, e, "startpos moves e2e4", []string{"d7d5", "e4d5", "d8d5"}, check)
			pp3wideThreatWalk(t, e, "startpos moves e2e4", []string{"e7e5", "g1f3", "b8c6"}, check)
		}
		t.Logf("H%d %d traces both dispatches worst=%d bucket=%d lane=%d threatAVX2=%t nativeStages=%t", h, count, proof.margin, proof.bucket, proof.lane, pp3wideThreatAVX2, v4NativeAudit != nil)
	}
}
