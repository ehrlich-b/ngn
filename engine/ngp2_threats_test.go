package engine

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

// Keep corresponding halves of the paired transformer and both L1 perspectives.
func narrowPP3Wide(w *NGNN1Network, h int) *NGNN1Network {
	n, g := *w, *w.ngp2
	n.ngp2 = &g
	n.hidden = h
	crop := func(src []int16) []int16 {
		out := make([]int16, len(src)/w.hidden*h)
		for i := 0; i < len(out); i += h / 2 {
			copy(out[i:i+h/2], src[i/h*w.hidden+(i%h)/(h/2)*(w.hidden/2):])
		}
		return out
	}
	n.weights, n.bias, g.pp3wide = crop(w.weights), crop(w.bias), crop(w.ngp2.pp3wide)
	for i := range g.heads {
		src := g.heads[i].l1Weight
		half := h * ngp2L1 / 2
		g.heads[i].l1Weight = append(append([]int8{}, src[:half]...), src[len(src)/2:len(src)/2+half]...)
	}
	g.compactMargin = n.compactInputMargin()
	n.compactInput = g.compactMargin >= 0
	return &n
}

func patternedThreats(h int) *pp3wideThreatWeights {
	table := newZeroThreatWeights(h)
	x := uint32(12345)
	for i := range table.weights {
		x = x*1664525 + 1013904223
		table.weights[i] = 1 - 2*int8(x>>31)
	}
	return table
}

type pp3wideThreatUndo struct {
	move  Move
	ep    Square
	state PositionState
	clock uint8
}

func pp3wideThreatWalk(t *testing.T, e *workerEvaluator, fen string, pv []string, observe func(*Position)) {
	t.Helper()
	var pos *Position
	var err error
	if opening, ok := strings.CutPrefix(fen, "startpos moves "); ok {
		pos = newUCIStartingPosition()
		for _, name := range strings.Fields(opening) {
			move, err := ParseUCIMove(pos, name)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, _, legal := pos.MakeMove(move); !legal {
				t.Fatalf("illegal opening move %s", name)
			}
		}
	} else {
		pos, err = ParseFEN(strings.TrimPrefix(fen, "fen "))
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Reset(pos); err != nil {
		t.Fatal(err)
	}
	observe(pos)
	var undos []pp3wideThreatUndo
	for _, name := range pv {
		if name == "null" {
			transition := e.mustPrepareNull(pos)
			ep := pos.MakeNullMove()
			e.mustPushMadeNull(pos, transition, ep)
			undos = append(undos, pp3wideThreatUndo{ep: ep})
		} else {
			move, err := ParseUCIMove(pos, name)
			if err != nil {
				t.Fatalf("%s move %s: %v", fen, name, err)
			}
			transition := e.mustPrepareMove(pos, move)
			ep, state, clock, legal := pos.MakeMove(move)
			if !legal {
				t.Fatalf("%s move %s is illegal", fen, name)
			}
			e.mustPushMadeMove(pos, transition, move, state, ep, clock)
			undos = append(undos, pp3wideThreatUndo{move, ep, state, clock})
		}
		observe(pos)
	}
	for i := len(undos) - 1; i >= 0; i-- {
		undo := undos[i]
		if undo.move == EmptyMove {
			pos.UnMakeNullMove(undo.ep)
		} else {
			pos.UnMakeMove(undo.move, undo.state, undo.ep, undo.clock)
		}
		e.mustPop()
		observe(pos)
	}
}

func TestT50416Layout(t *testing.T) {
	rows := threatRows()
	// Digest of six-byte T50416 tuples from scalar coordinate geometry.
	tuples := make([][6]byte, pp3wideThreatFeatures)
	count := 0
	for a := range rows {
		for from := range rows[a] {
			for to := range rows[a][from] {
				for v, id := range rows[a][from][to] {
					if id == 0 {
						continue
					}
					count++
					tuples[id-1] = [6]byte{byte(a / 6), byte(a % 6), byte(v / 6), byte(v % 6), byte(from), byte(to)}
				}
			}
		}
	}
	hash := sha256.New()
	for _, tuple := range tuples {
		hash.Write(tuple[:])
	}
	if count != 50416 || fmt.Sprintf("%x", hash.Sum(nil)) != "b3761c409f9409bc745184cd1f57dd9b44f90a603bd3453267fa7a150b82253f" {
		t.Fatalf("T50416 rows=%d digest=%x", count, hash.Sum(nil))
	}
	storage := sha256.New()
	if err := binary.Write(storage, binary.LittleEndian, rows); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprintf("%x", storage.Sum(nil)) != "81ab1f2e97c2b468c7ae0ca0d65edfbb42b01fbdc11d85c352fa1de6d6a1399c" {
		t.Fatalf("T50416 storage digest=%x", storage.Sum(nil))
	}
	t.Logf("T50416 rows=%d digest=%x storage=%x", count, hash.Sum(nil), storage.Sum(nil))
	if rows[0][8][17][1] != 1 || rows[0][8][17][7] != 169 || rows[0][8][17][9] != 253 || rows[1][0][10][0] != 337 || rows[1][0][17][0] != 338 || rows[1][8][2][1] != 621 || rows[1][2][8][1] != 0 || rows[6][55][46][1] != 25292 || rows[10][63][62][10] != 50416 {
		t.Fatal("T50416 anchors")
	}
}

// Enumerate all visible contacts afresh, without incremental masks or cached targets.
func fullThreats(n *NGNN1Network, pos *Position, table *pp3wideThreatWeights, want []int32) {
	for from, attacker := range pos.Board.mailbox {
		if !validPiece(attacker) || attacker.Type() == King {
			continue
		}
		color := attacker.Color()
		for to, victim := range pos.Board.mailbox {
			if !validPiece(victim) || to == from {
				continue
			}
			dr, df := to/8-from/8, to%8-from%8
			ar, af := abs(dr), abs(df)
			attack := false
			switch attacker.Type() {
			case Pawn:
				forward := 1
				if color == Black {
					forward = -1
				}
				attack = dr == forward && af == 1 && from/8 > 0 && from/8 < 7
			case Knight:
				attack = ar*af == 2
			case Bishop:
				attack = ar == af
			case Rook:
				attack = dr == 0 || df == 0
			case Queen:
				attack = ar == af || dr == 0 || df == 0
			}
			if !attack {
				continue
			}
			if attacker.Type() == Bishop || attacker.Type() == Rook || attacker.Type() == Queen {
				rstep, fstep := 0, 0
				if dr > 0 {
					rstep = 1
				} else if dr < 0 {
					rstep = -1
				}
				if df > 0 {
					fstep = 1
				} else if df < 0 {
					fstep = -1
				}
				for r, f := from/8+rstep, from%8+fstep; r != to/8 || f != to%8; r, f = r+rstep, f+fstep {
					if pos.Board.mailbox[r*8+f] != NoPiece {
						attack = false
						break
					}
				}
			}
			if !attack {
				continue
			}

			for p, view := range []Color{White, Black} {
				flip := 0
				if view == Black {
					flip = 56
				}
				for sq, piece := range pos.Board.mailbox {
					if piece == GetPiece(King, view) && sq%8 >= 4 {
						flip ^= 7
					}
				}
				code := func(piece Piece) int {
					k := int(piece.Type() - 1)
					if piece.Color() != view {
						k += 6
					}
					return k
				}
				row := threatRows()[code(attacker)][from^flip][to^flip][code(victim)]
				if row != 0 {
					off := int(row-1) * n.hidden
					for i, w := range table.weights[off : off+n.hidden] {
						want[p*n.hidden+i] += int32(w)
					}
				}
			}
		}
	}
}

func checkPP3WideThreatAccumulator(t *testing.T, e *workerEvaluator, pos *Position, want []int32) {
	t.Helper()
	s, n := e.nnue, e.nnue.network
	acc := s.at(e.depth)
	n.refresh(pos, want)
	fullThreats(n, pos, e.model.identity.pp3wideThreats, want)
	if !slices.Equal(acc, want) {
		for i := range want {
			if acc[i] != want[i] {
				t.Fatalf("ply %d lane %d = %d, want %d: %s", e.depth, i, acc[i], want[i], GenerateFEN(pos))
			}
		}
	}
}

func TestPP3WideThreatPV(t *testing.T) {
	trace := os.Getenv("PP3WIDE_THREAT_PV")
	if trace == "" {
		t.Skip("supply the eight-ply PV fixture")
	}
	n, err := LoadNGNN1(os.Getenv("PP3WIDE_THREAT_NET"))
	if err != nil || !n.hasPP3Wide() || n.hidden != 2048 {
		t.Fatalf("need H2048: %v", err)
	}
	data, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []int{768, 512} {
		checkPP3WideThreatPV(t, narrowPP3Wide(n, h), patternedThreats(h), data)
	}
}
func checkPP3WideThreatPV(t *testing.T, n *NGNN1Network, weights *pp3wideThreatWeights, data []byte) {
	model := evaluatorModel{identity: evaluatorModelIdentity{
		backend: evaluatorBackendNGNN1, network: n, pp3wideThreats: weights,
	}}
	e, err := model.newWorker(new(hceEvaluator))
	if err != nil {
		t.Fatal(err)
	}
	if !e.nnue.compactInput() {
		t.Fatal("expected compact input")
	}
	hash := sha256.New()
	var comparisons, changedScores int
	boards := make(map[uint64]bool)
	base := make([]int32, 2*n.hidden)
	want := make([]int32, 2*n.hidden)
	check := func(pos *Position) {
		if comparisons%17 == 0 {
			if boards[pos.Hash()] {
				t.Fatalf("duplicate board: %s", GenerateFEN(pos))
			}
			boards[pos.Hash()] = true
		}
		got := e.nnue.evaluateNGP2Position(e.depth, pos, false)
		checkPP3WideThreatAccumulator(t, e, pos, want)
		n.refresh(pos, base)
		p := 0
		if pos.Turn() == Black {
			p = 1
		}
		b := n.bucket(pos)
		psqt := e.nnue.psqtStack[e.nnue.frames[e.depth].slot]
		diff := int64(psqt[p][b]) - int64(psqt[p^1][b])
		before := ngp2EvaluateGo(&n.ngp2.heads[b], base[p*n.hidden:][:n.hidden], base[(p^1)*n.hidden:][:n.hidden], diff)
		after := ngp2EvaluateGo(&n.ngp2.heads[b], want[p*n.hidden:][:n.hidden], want[(p^1)*n.hidden:][:n.hidden], diff)
		if got != after {
			t.Fatalf("ply %d score = %d, want %d: %s", e.depth, got, after, GenerateFEN(pos))
		}
		if before != after {
			changedScores++
		}
		if err := binary.Write(hash, binary.LittleEndian, want); err != nil {
			t.Fatal(err)
		}
		comparisons++
	}
	rows := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(rows) != 1000 {
		t.Fatalf("need 1000 positions, found %d", len(rows))
	}
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		fen, path, _ := strings.Cut(row, "\t")
		pv := strings.Fields(path)
		if len(pv) != 8 || seen[fen] {
			t.Fatalf("need distinct position and full eight plies: %s", row)
		}
		seen[fen] = true
		pp3wideThreatWalk(t, e, fen, pv, check)
	}
	if comparisons != 17000 || changedScores == 0 {
		t.Fatalf("comparisons=%d changed_scores=%d", comparisons, changedScores)
	}
	if mode := os.Getenv("PP3WIDE_THREAT_AVX2"); mode != fmt.Sprint(pp3wideThreatAVX2) {
		t.Fatalf("expected AVX2=%s, built AVX2=%t", mode, pp3wideThreatAVX2)
	}
	fmt.Printf("width=%d positions=1000 plies_each=8 checks=%d changed_scores=%d avx2=%t compact=%t\n", n.hidden, comparisons, changedScores, pp3wideThreatAVX2, e.nnue.compactInput())
	fmt.Printf("accumulator-sha256 %x\n", hash.Sum(nil))
	for _, wide := range []bool{false, true} {
		if wide {
			weights.weights[0] = 126
			e, err = model.newWorker(new(hceEvaluator))
			if err != nil || e.nnue.compactInput() {
				t.Fatal("expected wide fallback", err)
			}
		}
		verify := func(pos *Position) { checkPP3WideThreatAccumulator(t, e, pos, want) }
		pp3wideThreatWalk(t, e, "4k3/1p1p4/8/4P3/8/8/P4Ppp/R3K3 w Q - 0 1", []string{"e1c1", "d7d5", "e5d6", "h2h1q"}, verify)
		pp3wideThreatWalk(t, e, "7k/8/8/8/8/1n6/P7/3K4 w - - 0 1", []string{"null", "null", "d1e1"}, verify)
	}
}

// Check one complete four-variant session before reporting any prices.
// Opposite timing biases in separate sessions must never cancel out.
func checkPP3WideControl(ratios []float64) (float64, bool) {
	if len(ratios) != 4*(60+60+30) {
		return 0, false
	}
	ordered := slices.Clone(ratios)
	slices.Sort(ordered)
	mid := len(ordered) / 2
	median := (ordered[mid-1] + ordered[mid]) / 2
	return median, median >= 0.995 && median <= 1.005
}

func TestT50416SessionControl(t *testing.T) {
	session := func(ratio float64) []float64 {
		values := make([]float64, 600)
		for i := range values {
			values[i] = ratio
		}
		return values
	}
	low, high := session(0.991488), session(1.010545)
	for _, invalid := range [][]float64{low, high, append(low, high...), session(1)[:599]} {
		if median, ok := checkPP3WideControl(invalid); ok {
			t.Fatalf("accepted %d samples with median %g", len(invalid), median)
		}
	}
	for _, ratio := range []float64{0.995, 1, 1.005} {
		if median, ok := checkPP3WideControl(session(ratio)); !ok || median != ratio {
			t.Fatalf("rejected valid control %g", ratio)
		}
	}
}
