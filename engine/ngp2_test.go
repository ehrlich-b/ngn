package engine

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// A minimal known-good wire image with nonzero FT, head, and signed PSQT
// contributions. Large trainer-exported fixtures are exercised separately.
func ngp2TestFile() []byte {
	const width, kings = 64, 2
	const rows = kings * ngnn1Features
	const psqtOffset = ngp2HeaderSize + 2*(rows+1)*width
	const headOffset = psqtOffset + rows*ngp2Buckets*4
	data := make([]byte, headOffset+ngp2Buckets*(4+2*width)+4)
	copy(data, ngp2Magic)
	le := binary.LittleEndian
	for i, v := range [...]uint32{ngp2Version, width, kings, ngp2Affine, ngp2Buckets, 0, 0} {
		le.PutUint32(data[4+i*4:], v)
	}
	for sq := 0; sq < 64; sq++ {
		data[32+sq] = byte(sq / 16 % kings)
	}
	for i := 0; i < width; i++ {
		le.PutUint16(data[ngp2HeaderSize+2*i:], 200)
	}
	for i := 0; i < rows; i++ {
		le.PutUint16(data[ngp2HeaderSize+2*width+2*i*width:], uint16(i%23))
		for bucket := 0; bucket < ngp2Buckets; bucket++ {
			w := int32((i%61)*(bucket+1) - 173)
			le.PutUint32(data[psqtOffset+4*(i*ngp2Buckets+bucket):], uint32(w))
		}
	}
	for bucket := 0; bucket < ngp2Buckets; bucket++ {
		offset := headOffset + bucket*(4+2*width)
		le.PutUint32(data[offset:], uint32(1000+bucket*512))
		le.PutUint16(data[offset+4:], uint16(3+bucket))
	}
	ngp2TestSeal(data)
	return data
}

func ngp2TestSeal(data []byte) {
	end := len(data) - 4
	binary.LittleEndian.PutUint32(data[end:], crc32.ChecksumIEEE(data[:end]))
}

func TestNGP2EvalFile(t *testing.T) {
	dir := t.TempDir()
	write := func(t *testing.T, name string, data []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	data := ngp2TestFile()
	pairedSpec, paired := pairedTestData(16, false)
	pairedDesc := write(t, "paired.json", pairedTestJSON(t, pairedSpec))
	rawDesc := write(t, "raw.json", []byte(`{
		"version":1, "family":"ngn-single", "features":"relative-768",
		"widths":[1], "activations":["crelu"], "stacks":1,
		"stack_rule":"ngn-piece-count", "quantization":[8,2],
		"encoding":"ngn-i16le", "output_scale":16
	}`))
	const rawSize = 2*(ngnn1Features+1+2) + 4
	const legacyPath = "../testdata/ngnn3/random_h32_k8_b8.nnue"
	legacyFile, err := os.ReadFile(legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	legacy := ngnn3TestBytes(16, 1, 1, false)
	const psqtOffset = ngp2HeaderSize + (2*ngnn1Features+1)*64*2
	const headOffset = psqtOffset + 2*ngnn1Features*ngp2Buckets*4
	tests := []struct {
		name, want string
		edit       func([]byte) []byte
		reseal     bool
	}{
		{"magic", "magic", func(b []byte) []byte { b[0] = 'X'; return b }, true},
		{"version", "version", func(b []byte) []byte { b[4] = ngp2T50416Version + 1; return b }, true},
		{"width", "width", func(b []byte) []byte { b[8]++; return b }, true},
		{"bucket count", "bucket count", func(b []byte) []byte { b[12] = 33; return b }, true},
		{"kind", "kind", func(b []byte) []byte { b[16]++; return b }, true},
		{"psqt count", "PSQT count", func(b []byte) []byte { b[20] = 4; return b }, true},
		{"flags", "flags", func(b []byte) []byte { b[24] = 1; return b }, true},
		{"reserved", "reserved", func(b []byte) []byte { b[28] = 1; return b }, true},
		{"map", "map", func(b []byte) []byte { b[32] = 2; return b }, true},
		{"crc", "CRC", func(b []byte) []byte { b[len(b)-1] ^= 1; return b }, false},
		{"trailing", "trailing", func(b []byte) []byte { return append(b, 0) }, false},
		{"head overflow", "int32", func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[headOffset:], 1<<31-1)
			return b
		}, true},
		{"psqt overflow", "int32", func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[psqtOffset:], 1<<31-1)
			return b
		}, true},
	}

	for _, active := range []struct {
		name, backend, path, descriptor string
	}{
		{"legacy", EvaluatorBackendNGNN3Name, legacyPath, ""},
		{"ngp1", EvaluatorBackendPairedName, write(t, "ngp1", paired), pairedDesc},
		{"ngp2", EvaluatorBackendNGP2Name, write(t, "ngp2", data), ""},
	} {
		t.Run(active.name, func(t *testing.T) {
			var out bytes.Buffer
			u := NewUCIEngine()
			stage := func(path string) {
				if reportEmbeddedNetSHA256 {
					u.handleEvalSpecOption(path, &out)
				} else {
					u.handleCommand("setoption name EvalSpec value "+path, &out)
				}
				if out.Len() != 0 {
					t.Fatalf("stage EvalSpec: %s", &out)
				}
			}
			if err := u.searcher.ResizeHash(1); err != nil {
				t.Fatal(err)
			}
			if active.descriptor != "" {
				stage(active.descriptor)
			}
			u.handleCommand("position startpos", &out)
			u.handleCommand("setoption name EvalFile value "+active.path, &out)
			u.handleCommand("setoption name UseNNUE value true", &out)
			u.handleCommand("eval file", &out)
			weights, err := os.ReadFile(active.path)
			if err != nil {
				t.Fatal(err)
			}
			wantSHA := fmt.Sprintf("info string eval sha256 %x\n", sha256.Sum256(weights))
			if !strings.Contains(out.String(), wantSHA) {
				t.Fatalf("expected %q in %q", wantSHA, out.String())
			}
			score, backend, err := u.searcher.EvaluateSelected(u.position)
			if err != nil || backend != active.backend || strings.Contains(out.String(), "info string error") ||
				!strings.Contains(out.String(), "info string eval file "+active.path) ||
				(active.name == "ngp2" && (score == 0 || !strings.Contains(out.String(), "policy raw-NGP2"))) {
				t.Fatalf("load %s: score %d, backend %s, %v, %s", active.name, score, backend, err, &out)
			}

			reject := func(t *testing.T, path, want string, size int) {
				t.Helper()
				config := u.evaluatorConfigSnapshot()
				before, beforeBackend, err := u.searcher.EvaluateSelected(u.position)
				if err != nil || beforeBackend != active.backend {
					t.Fatalf("before rejection: backend %s, %v", beforeBackend, err)
				}
				out.Reset()
				u.handleCommand("setoption name EvalFile value "+path, &out)
				after, afterBackend, err := u.searcher.EvaluateSelected(u.position)
				if err != nil || after != before || afterBackend != beforeBackend ||
					u.evaluatorConfigSnapshot() != config ||
					!strings.Contains(out.String(), "info string error eval option:") ||
					!strings.Contains(out.String(), want) || !strings.Contains(out.String(), "keeping current evaluator") {
					t.Fatalf("rejected load (%d bytes): backend %s -> %s, score %d -> %d, eval error %v, UCI: %q",
						size, beforeBackend, afterBackend, before, after, err, &out)
				}
			}

			t.Run("empty_truncated", func(t *testing.T) {
				reject(t, write(t, "bad", nil), "header", 0)
				t.Log(strings.TrimSpace(out.String()))
			})
			t.Run("missing", func(t *testing.T) {
				reject(t, filepath.Join(dir, "missing"), "missing", -1)
			})
			for _, tc := range tests {
				t.Run(tc.name, func(t *testing.T) {
					b := tc.edit(bytes.Clone(data))
					if tc.reseal {
						ngp2TestSeal(b)
					}
					reject(t, write(t, "bad", b), tc.want, len(b))
				})
			}

			out.Reset()
			stage(rawDesc)
			t.Run("raw_collision", func(t *testing.T) {
				reject(t, write(t, "bad", legacyFile[:rawSize]), "NGNN1 weights", rawSize)
				t.Logf("rejected %d-byte NGNN3 prefix with raw descriptor staged, retained %s at %d cp", rawSize, backend, score)
			})
			for _, native := range []struct {
				name string
				wire []byte
			}{
				{"ngnn3", legacy},
				{"ngp1", paired},
				{"ngp2", data},
			} {
				t.Run("staged_raw/"+native.name, func(t *testing.T) {
					for _, cut := range []int{0, 1, 2, 3, 4, 23, 24, 32, 84, 95, 96, rawSize, len(native.wire) - 1} {
						t.Run(strconv.Itoa(cut), func(t *testing.T) {
							reject(t, write(t, "bad", native.wire[:cut]), "", cut)
						})
					}
					if os.Getenv("NGP2_EXHAUSTIVE_EVALFILE") != "" {
						path := write(t, "bad", native.wire)
						f, err := os.OpenFile(path, os.O_WRONLY, 0600)
						if err != nil {
							t.Fatal(err)
						}
						defer f.Close()
						for cut := len(native.wire) - 1; cut >= 0; cut-- {
							if err := f.Truncate(int64(cut)); err != nil {
								t.Fatal(err)
							}
							reject(t, path, "", cut)
						}
						t.Logf("rejected every prefix from 0 through %d bytes", len(native.wire)-1)
					}
				})
			}
			if active.name == "ngp1" {
				out.Reset()
				stage(pairedDesc)
				t.Run("paired_truncated", func(t *testing.T) {
					reject(t, write(t, "bad", paired[:len(paired)-1]), "weight length", len(paired)-1)
				})
			}
		})
	}
}

func ngp2Seeds(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile("../testdata/ngp2/seeds.fen")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func ngp2RandomMove(r *rand.Rand, moves []Move) Move {
	// Favor legal special moves while keeping the choice seeded.
	special := make([]Move, 0, 8)
	for _, move := range moves {
		if move.IsCastle() || move.IsEnPassant() || move.PromoType() != NoType {
			special = append(special, move)
		}
	}
	if len(special) != 0 && r.Intn(4) != 0 {
		return special[r.Intn(len(special))]
	}
	return moves[r.Intn(len(moves))]
}

func TestNGP2WritePositions(t *testing.T) {
	path := os.Getenv("NGP2_POSITIONS")
	if path == "" {
		t.Skip("set NGP2_POSITIONS to generate the trainer parity corpus")
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := bufio.NewWriter(f)
	seeds := ngp2Seeds(t)
	random := rand.New(rand.NewSource(92005))
	seen := make(map[string]bool)
	for game := 0; len(seen) < 10000; game++ {
		pos, err := ParseFEN(seeds[game%len(seeds)])
		if err != nil {
			t.Fatal(err)
		}
		for ply := 0; ply <= 100 && len(seen) < 10000; ply++ {
			fen := GenerateFEN(pos)
			key := strings.Join(strings.Fields(fen)[:2], " ")
			if !seen[key] {
				seen[key] = true
				if _, err := fmt.Fprintln(out, fen); err != nil {
					t.Fatal(err)
				}
			}
			moves := GenerateLegalMoves(pos)
			if len(moves) == 0 {
				break
			}
			pos.MakeMove(ngp2RandomMove(random, moves))
		}
	}
	if err := out.Flush(); err != nil {
		t.Fatal(err)
	}
}

func TestNGP2TrainerParity(t *testing.T) {
	dir := os.Getenv("NGP2_FIXTURES")
	if dir == "" {
		t.Skip("set NGP2_FIXTURES and NGP2_POSITIONS to run trainer parity")
	}
	if ngp2AVX2Build && !ngp2FixtureHasAVX2() {
		t.Fatal("AVX2 parity requires an AVX2-capable host")
	}
	data, err := os.ReadFile(os.Getenv("NGP2_POSITIONS"))
	if err != nil {
		t.Fatal(err)
	}
	fens := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(fens) != 10000 {
		t.Fatalf("want 10,000 FENs, got %d", len(fens))
	}
	pos := make([]*Position, len(fens))
	for i, fen := range fens {
		pos[i], err = ParseFEN(fen)
		if err != nil {
			t.Fatalf("%s: %v", fen, err)
		}
	}
	for _, name := range []string{"h64-head1", "h64-head2", "h1024-head1", "h1024-head2", "h64-head1-extreme", "h64-head2-extreme"} {
		t.Run(name, func(t *testing.T) {
			n, err := LoadNGNN1(filepath.Join(dir, name+".nnue"))
			if err != nil {
				t.Fatal(err)
			}
			values, err := os.ReadFile(filepath.Join(dir, name+".cp"))
			if err != nil {
				t.Fatal(err)
			}
			scores := strings.Fields(string(values))
			if len(scores) != len(pos) {
				t.Fatalf("expected %d reference scores, got %d", len(pos), len(scores))
			}
			st := ngnn1State{network: n}
			var widePositive, wideNegative bool
			var differences int
			var maxDelta int
			var mutant *NGNN1Network
			if name == "h64-head1" {
				mutant, err = LoadNGNN1(filepath.Join(dir, "mutated-weight.nnue"))
				if err != nil {
					t.Fatal(err)
				}
			}
			for i, p := range pos {
				want, err := strconv.Atoi(scores[i])
				if err != nil {
					t.Fatal(err)
				}
				st.reset(p)
				acc := st.at(0)
				us, them := acc[:n.hidden], acc[n.hidden:]
				a, b := 0, 1
				if p.Turn() == Black {
					us, them, a, b = them, us, b, a
				}
				bucket := n.bucket(p)
				var diff int64
				if st.psqtStack != nil {
					diff = int64(st.psqtStack[0][a][bucket]) - int64(st.psqtStack[0][b][bucket])
				}
				got := ngp2EvaluateGo(&n.ngp2.heads[bucket], us, them, diff)
				dispatched := st.evaluatePosition(0, p, n)
				if got != want || dispatched != want {
					t.Fatalf("%s: trainer=%d scalar=%d dispatched=%d", fens[i], want, got, dispatched)
				}
				widePositive = widePositive || slices.Max(acc) > 32767
				wideNegative = wideNegative || slices.Min(acc) < -32768
				if mutant != nil {
					changed := ngp2Evaluate(&mutant.ngp2.heads[bucket], us, them, diff)
					delta := abs(changed - want)
					if delta != 0 {
						differences++
						maxDelta = max(maxDelta, delta)
					}
				}
			}
			if strings.HasSuffix(name, "extreme") && (!widePositive || !wideNegative) {
				t.Fatal("extreme fixture failed to exercise both wide saturation directions")
			}
			if mutant != nil {
				if differences == 0 {
					t.Fatal("one-weight-byte control made no difference")
				}
				t.Logf("single-byte weight control: %d mismatches, max %d cp", differences, maxDelta)
			}
			t.Logf("%d positions, max difference 0 cp (AVX2=%t)", len(pos), ngp2FixtureHasAVX2())
		})
	}
}

func TestNGP2Incremental(t *testing.T) {
	n, err := ReadNGNN1(bytes.NewReader(ngp2TestFile()))
	if err != nil {
		t.Fatal(err)
	}
	games := 4
	if dir := os.Getenv("NGP2_FIXTURES"); dir != "" {
		n, err = LoadNGNN1(filepath.Join(dir, "h64-head2-extreme.nnue"))
		if err != nil {
			t.Fatal(err)
		}
		games = 200
	}
	worker, err := (evaluatorModel{identity: evaluatorModelIdentity{
		backend: evaluatorBackendNGNN1, network: n,
	}}).newWorker(new(hceEvaluator))
	if err != nil {
		t.Fatal(err)
	}
	seeds := ngp2Seeds(t)
	random := rand.New(rand.NewSource(21107))
	var castles, promotions, ep, buckets, mirrors, nulls int
	full := make([]int32, 2*n.hidden)
	check := func(pos *Position) {
		t.Helper()
		n.refresh(pos, full)
		if got := worker.nnue.at(worker.depth); !slices.Equal(got, full) {
			t.Fatalf("FT mismatch at ply %d: %s", worker.depth, GenerateFEN(pos))
		}
		var want [2][ngp2Buckets]int32
		for p, color := range [...]Color{White, Black} {
			context := n.kingContext(pos, color)
			for square, piece := range pos.Board.mailbox {
				if validPiece(piece) {
					feature := context.feature(ngnn1Feature(piece, Square(square), color))
					for b, weight := range n.ngp2.psqt[feature] {
						want[p][b] += weight
					}
				}
			}
		}
		slot := worker.nnue.frames[worker.depth].slot
		if got := worker.nnue.psqtStack[slot]; got != want {
			t.Fatalf("PSQT mismatch at ply %d: %s\ngot %v want %v", worker.depth, GenerateFEN(pos), got, want)
		}
	}
	type undo struct {
		move  Move
		ep    Square
		state PositionState
		clock uint8
	}
	for attempted, completed := 0, 0; completed < games; attempted++ {
		if attempted > 3*games+20 {
			t.Fatalf("ran out of attempts after %d completed walks", completed)
		}
		pos, err := ParseFEN(seeds[attempted%len(seeds)])
		if err != nil {
			t.Fatal(err)
		}
		if err := worker.Reset(pos); err != nil {
			t.Fatal(err)
		}
		check(pos)
		var history []undo
		for len(history) < 100 {
			moves := GenerateLegalMoves(pos)
			if len(moves) == 0 {
				break
			}
			if len(history)%17 == 4 && !pos.IsInCheck() {
				null := worker.mustPrepareNull(pos)
				oldEP := pos.MakeNullMove()
				worker.mustPushMadeNull(pos, null, oldEP)
				check(pos)
				pos.UnMakeNullMove(oldEP)
				worker.mustPop()
				check(pos)
				nulls++
			}
			move := ngp2RandomMove(random, moves)
			if move.IsCastle() {
				castles++
			}
			if move.PromoType() != NoType {
				promotions++
			}
			if move.IsEnPassant() {
				ep++
			}
			if move.MovingPiece().Type() == King {
				a := n.contextAt(move.Source(), pos.Turn())
				b := n.contextAt(move.Destination(), pos.Turn())
				if a.bucket != b.bucket {
					buckets++
				}
				if a.mirror != b.mirror {
					mirrors++
				}
			}
			transition := worker.mustPrepareMove(pos, move)
			epSquare, state, clock, legal := pos.MakeMove(move)
			if !legal {
				t.Fatalf("generated illegal move %s", move.ToString())
			}
			worker.mustPushMadeMove(pos, transition, move, state, epSquare, clock)
			history = append(history, undo{move, epSquare, state, clock})
			check(pos)
		}
		if len(history) == 100 {
			completed++
		}
		for i := len(history) - 1; i >= 0; i-- {
			entry := history[i]
			pos.UnMakeMove(entry.move, entry.state, entry.ep, entry.clock)
			worker.mustPop()
			check(pos)
		}
	}
	if games == 200 && min(castles, promotions, ep, buckets, mirrors, nulls) == 0 {
		t.Fatal("special-move coverage incomplete")
	}
	t.Logf("%d 100-ply games plus shorter walks: castling=%d promotions=%d en-passant=%d bucket-switches=%d mirror-switches=%d nulls=%d",
		games, castles, promotions, ep, buckets, mirrors, nulls)
}

var ngp2BenchScore int

func BenchmarkNGP2Head(b *testing.B) {
	dir := os.Getenv("NGP2_FIXTURES")
	if dir == "" {
		b.Skip("set NGP2_FIXTURES to benchmark the H1024 stack head")
	}
	n, err := LoadNGNN1(filepath.Join(dir, "h1024-head2.nnue"))
	if err != nil {
		b.Fatal(err)
	}
	pos, err := ParseFEN("r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1")
	if err != nil {
		b.Fatal(err)
	}
	state := ngnn1State{network: n}
	state.reset(pos)
	acc := state.at(0)
	bucket := n.bucket(pos)
	psqt := state.psqtStack[0]
	diff := int64(psqt[0][bucket]) - int64(psqt[1][bucket])
	for _, method := range []struct {
		name string
		eval func(*ngp2Head, []int32, []int32, int64) int
	}{
		{"scalar", ngp2EvaluateGo}, {"AVX2", ngp2Evaluate},
	} {
		b.Run(method.name, func(b *testing.B) {
			if method.name == "AVX2" && !ngp2FixtureHasAVX2() {
				b.Skip("AVX2 unavailable")
			}
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				ngp2BenchScore = method.eval(&n.ngp2.heads[bucket], acc[:n.hidden], acc[n.hidden:], diff)
			}
		})
	}
}

func TestNGP2HeadBoundaries(t *testing.T) {
	var us, them [ngnn1MaxHidden]int32
	for i := range us {
		us[i], them[i] = 32768, 260
	}
	for _, tc := range []struct {
		bias int32
		diff int64
		want int
	}{
		{63, 1, 0}, {63, 3, 1}, {-63, -1, 0}, {-63, -3, -1},
		{0, 2147483647, 24999}, {0, -2147483647, -24999},
		{2147483647, 0, 24999}, {-2147483648, 0, -24999},
	} {
		for _, head := range []*ngp2Head{
			{outputBias: tc.bias, affine: make([]int16, 64)},
			{outputBias: tc.bias, l1Weight: make([]int8, 64*ngp2L1)},
		} {
			scalar := ngp2EvaluateGo(head, us[:64], them[:64], tc.diff)
			got := ngp2Evaluate(head, us[:64], them[:64], tc.diff)
			if scalar != tc.want || got != tc.want {
				t.Fatalf("bias=%d PSQT diff=%d: scalar=%d dispatched=%d want %d", tc.bias, tc.diff, scalar, got, tc.want)
			}
		}
	}

	// The unsigned contribution exceeds MaxInt32 before adding the signed
	// bias. The validated, biased output is small enough to avoid clipping.
	const required int64 = 1<<31 + 512
	head := &ngp2Head{outputBias: -1 << 31, affine: make([]int16, ngnn1MaxHidden)}
	count := required / (32767 * pairedInputMax)
	for i := int64(0); i < count; i++ {
		head.affine[i] = 32767
	}
	head.affine[count] = int16((required / pairedInputMax) % 32767)
	if err := head.checkBounds(0); err != nil {
		t.Fatal(err)
	}
	want := int((required - required%pairedInputMax - 1<<31) / pairedScoreDivisor)
	if scalar, got := ngp2EvaluateGo(head, us[:], them[:], 0), ngp2Evaluate(head, us[:], them[:], 0); scalar != want || got != want {
		t.Fatalf("wide affine reduction: scalar=%d dispatched=%d want %d", scalar, got, want)
	}
}

func TestNGP2CompactHead(t *testing.T) {
	random := rand.New(rand.NewSource(717))
	for _, width := range []int{64, 1280, ngnn1MaxHidden} {
		for bucket := 0; bucket < ngp2Buckets; bucket++ {
			head := ngp2Head{l1Weight: make([]int8, ngp2L1*width),
				skipWeight: int32(random.Intn(8192) - 4096), outputBias: int32(random.Intn(2048) - 1024)}
			for i := range head.l1Weight {
				head.l1Weight[i] = int8(random.Uint32())
			}
			for i := range head.l1Bias {
				head.l1Bias[i] = int32(random.Intn(8192) - 4096)
			}
			for i := range head.l2Weight {
				head.l2Weight[i] = int8(random.Uint32())
			}
			for i := range head.l2Bias {
				head.l2Bias[i] = int32(random.Intn(8192) - 4096)
				head.outputWeight[i] = int8(random.Uint32())
			}
			us, them := make([]int16, width), make([]int16, width)
			wideUs, wideThem := make([]int32, width), make([]int32, width)
			for trial := 0; trial < 24; trial++ {
				for i := range us {
					us[i], them[i] = int16(random.Uint32()), int16(random.Uint32())
					if trial%3 == 1 && (i/4+trial)%3 != 0 {
						us[i], them[i] = 0, 0 // whole zero groups amid nonzero groups
					}
					if trial%3 == 2 {
						us[i], them[i] = int16(random.Intn(512)-128), int16(random.Intn(512)-128)
					}
					wideUs[i], wideThem[i] = int32(us[i]), int32(them[i])
				}
				var wantL1, goL1, gotL1 [ngp2L1 - 1]byte
				want := ngp2PositionalGo(&head, wideUs, wideThem, &wantL1)
				goScore := ngp2PositionalCompactGo(&head, us, them, &goL1)
				got := ngp2PositionalCompact(&head, us, them, &gotL1)
				if got != want || gotL1 != wantL1 || goScore != want || goL1 != wantL1 {
					t.Fatalf("width=%d bucket=%d trial=%d: dispatched=%d/%v compact Go=%d/%v want=%d/%v",
						width, bucket, trial, got, gotL1, goScore, goL1, want, wantL1)
				}
			}
		}
	}
}

func TestNGP2CompactBound(t *testing.T) {
	data := ngp2TestFile()
	for _, compact := range []bool{true, false} {
		if !compact {
			// Two distinct start-position squares can contribute large weights.
			for _, square := range []Square{A2, B2, G2, H2} {
				offset := ngp2HeaderSize + 2*64*(1+ngnn1Feature(WhitePawn, square, White))
				binary.LittleEndian.PutUint16(data[offset:], 32767)
			}
			ngp2TestSeal(data)
		}
		n, err := ReadNGNN1(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if n.compactInput != compact {
			t.Fatalf("compact=%t, want %t", n.compactInput, compact)
		}
		pos, err := ParseFEN("rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1")
		if err != nil {
			t.Fatal(err)
		}
		s := ngnn1State{network: n}
		s.reset(pos)
		want := make([]int32, 2*n.hidden)
		n.refresh(pos, want)
		if !compact && want[0] <= 32767 {
			t.Fatal("wide fixture must exercise an accumulator outside int16")
		}
		if got := s.at(0); !slices.Equal(got, want) {
			t.Fatal("root features differ from wide refresh")
		}
	}
}
