package engine

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/rand"
	"os"
	"slices"
	"strings"
	"testing"
)

func pp3wideTestFile(extreme bool) []byte {
	v2 := ngp2TestFile()
	const width = 64
	const offset = ngp2HeaderSize + (1+2*ngnn1Features)*width*2
	data := make([]byte, len(v2)+2*width*pp3wideRows)
	copy(data, v2[:offset])
	copy(data[offset+2*width*pp3wideRows:], v2[offset:])
	binary.LittleEndian.PutUint32(data[4:], ngp2PP3WideVersion)
	for row := 0; row < pp3wideRows; row++ {
		for lane := 0; lane < width; lane++ {
			value := int16((row*79+lane*7)%101 - 50)
			if extreme && lane < 2 {
				value = [2]int16{-32768, 32767}[lane]
			}
			binary.LittleEndian.PutUint16(data[offset+2*(row*width+lane):], uint16(value))
		}
	}
	ngp2TestSeal(data)
	return data
}

func TestNGP2PP3WideWire(t *testing.T) {
	v3 := pp3wideTestFile(false)
	for _, tc := range []struct {
		name, want string
		edit       func([]byte) []byte
	}{
		{"version 2", "", func([]byte) []byte { return ngp2TestFile() }},
		{"version 3", "", func(b []byte) []byte { return b }},
		{"truncated in PP", "weights", func(b []byte) []byte { return b[:len(b)/2] }},
		{"missing checksum byte", "weights", func(b []byte) []byte { return b[:len(b)-1] }},
		{"PP checksum", "CRC mismatch", func(b []byte) []byte { b[ngp2HeaderSize+(1+2*ngnn1Features)*64*2] ^= 1; return b }},
		{"trailing byte", "trailing", func(b []byte) []byte { return append(b, 0) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, err := ReadNGNN1(bytes.NewReader(tc.edit(bytes.Clone(v3))))
			if tc.want != "" {
				if err == nil || n != nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("expected %q, got %v", tc.want, err)
				}
				return
			}
			if err != nil || !n.valid() || n.hasPP3Wide() != (tc.name == "version 3") {
				t.Fatalf("loading %s: %v", tc.name, err)
			}
			if n.hasPP3Wide() && (len(n.ngp2.pp3wide) != 1488*64 || n.pp3wideRow(0)[0] != -50) {
				t.Fatal("incorrect PP offset or shape")
			}
			base, err := ReadNGNN1(bytes.NewReader(ngp2TestFile()))
			if err != nil || !slices.Equal(n.ngp2.psqt, base.ngp2.psqt) ||
				!slices.Equal(n.ngp2.heads[0].affine, base.ngp2.heads[0].affine) {
				t.Fatal("incorrect PSQT or head offset")
			}
		})
	}
}

func TestNGP2PP3WideIndices(t *testing.T) {
	pair := 0
	for a := 8; a < 56; a++ {
		for b := a + 1; b < 56; b++ {
			for perspective := 0; perspective < 2; perspective++ {
				for _, mirror := range []uint8{0, 7} {
					transform := perspective*56 ^ int(mirror)
					for code, colors := range [4][2]int{{0, 0}, {1, 1}, {0, 1}, {1, 0}} {
						var pawns pp3widePawns
						pawns[perspective^colors[0]] |= 1 << (a ^ transform)
						pawns[perspective^colors[1]] |= 1 << (b ^ transform)
						var rows []int
						pawns.visit(pp3widePawnRanks, perspective, mirror, func(row int) { rows = append(rows, row) })
						if abs(a%8-b%8) > 1 {
							if len(rows) != 0 {
								t.Fatalf("distant pair %d,%d has rows %v", a, b, rows)
							}
						} else if !slices.Equal(rows, []int{4*pair + code}) {
							t.Fatalf("pair %d,%d perspective %d mirror %d code %d: rows %v, want %d",
								a, b, perspective, mirror, code, rows, 4*pair+code)
						}
					}
				}
			}
			if abs(a%8-b%8) <= 1 {
				pair++
			}
		}
	}
	if pair != 372 {
		t.Fatalf("got %d pairs", pair)
	}
	t.Log("372 pairs × 4 colors × 2 perspectives × 2 mirrors verified")
}

func pp3wideWorker(t *testing.T, n *NGNN1Network, pos *Position) *workerEvaluator {
	t.Helper()
	e, err := (evaluatorModel{identity: evaluatorModelIdentity{
		backend: evaluatorBackendNGNN1, network: n,
	}}).newWorker(new(hceEvaluator))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Reset(pos); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestNGP2PP3WideSearchScore(t *testing.T) {
	pos, err := ParseFEN(ngp2RookEndgame)
	if err != nil {
		t.Fatal(err)
	}
	setSearchOptionForTest(t, &W2MaterialScale, 0)
	setSearchOptionForTest(t, &NNUERule50, 0)
	var workers []*workerEvaluator
	for _, data := range [][]byte{ngp2TestFile(), pp3wideTestFile(false)} {
		n, err := ReadNGNN1(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		e := pp3wideWorker(t, n, pos)
		workers = append(workers, e)
		bucket := n.bucket(pos)
		head := &n.ngp2.heads[bucket]
		clear(head.affine)
		head.outputBias = 4111
		psqt := &e.nnue.psqtStack[e.nnue.frames[0].slot]
		psqt[0][bucket], psqt[1][bucket] = 1337, -714

		if got := e.searchStaticEval(pos); got != 57 {
			t.Fatalf("PP_3Wide=%t: blended search score = %d cp, want 57 cp", n.hasPP3Wide(), got)
		}
		if got := e.nnue.evaluatePosition(0, pos, n); got != 48 {
			t.Fatalf("PP_3Wide=%t: raw diagnostic score = %d cp, want 48 cp", n.hasPP3Wide(), got)
		}
	}
	setSearchOptionForTest(t, &ngp2MatBase, 7800)
	setSearchOptionForTest(t, &ngp2Rule50, 200)
	pos.HalfMoveClock = 100
	for _, e := range workers {
		// Scale the blended score by (7800+500)/(7800+7800), then halve it.
		if got := e.searchStaticEval(pos); got != 15 || !e.Identity().usesNNUEClockDamping() {
			t.Fatalf("PP_3Wide=%t: material/clock score = %d cp (want 15) or clock missing from TT key",
				e.nnue.network.hasPP3Wide(), got)
		}
	}
	t.Log("v2/v3 both score 57 cp with the default blend, 48 cp raw, and 15 cp with material and clock settings")
}

func TestNGP2PP3WideSearchPanel(t *testing.T) {
	path := os.Getenv("PP3WIDE_PARITY_FENS")
	if path == "" {
		t.Skip("requires the trainer-exported parity panel")
	}
	fens, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var evaluators [3]SearchEngine
	for i, variable := range [...]string{"PP3WIDE_NET", "PP3WIDE_V2_NET", "PP3WIDE_ZERO_NET"} {
		net, err := loadEvalFile(os.Getenv(variable), nil)
		wantPP3Wide := i != 1
		if err != nil || net.ngn == nil || net.ngn.ngp2 == nil || net.ngn.hasPP3Wide() != wantPP3Wide {
			t.Fatalf("%s: expected an NGP2 net with PP_3Wide=%t, load error = %v", variable, wantPP3Wide, err)
		}
		if err := evaluators[i].SelectNGNN1Evaluator(net.ngn); err != nil {
			t.Fatal(err)
		}
	}
	var scores strings.Builder
	for _, fen := range strings.Split(strings.TrimSpace(string(fens)), "\n") {
		pos, err := ParseFEN(fen)
		if err != nil {
			t.Fatal(err)
		}
		var raw [3]int
		for i := range evaluators {
			score, backend, err := evaluators[i].EvaluateSelected(pos)
			if err != nil || backend != EvaluatorBackendNGP2Name {
				t.Fatalf("raw diagnostic for net %d: backend %s, error %v", i, backend, err)
			}
			raw[i] = score
		}
		fmt.Fprintf(&scores, "%d\t%d\t%d\t%d\t%d\n", raw[0], raw[1], raw[2],
			evaluators[1].worker.evaluator.searchStaticEval(pos),
			evaluators[2].worker.evaluator.searchStaticEval(pos))
	}
	if err := os.WriteFile(os.Getenv("PP3WIDE_PARITY_SCORES"), []byte(scores.String()), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestNGP2PP3WideQuietRefresh(t *testing.T) {
	for _, extreme := range []bool{false, true} {
		t.Run(fmt.Sprintf("wide=%t", extreme), func(t *testing.T) {
			n, err := ReadNGNN1(bytes.NewReader(pp3wideTestFile(extreme)))
			if err != nil {
				t.Fatal(err)
			}
			// Prime the destination bucket with different pawns.
			old, err := ParseFEN("4k3/8/8/3p4/2P5/2K5/8/8 w - - 0 1")
			if err != nil {
				t.Fatal(err)
			}
			e := pp3wideWorker(t, n, old)
			pos, err := ParseFEN("4k3/8/8/1p6/2P5/8/2K5/8 w - - 0 1")
			if err != nil {
				t.Fatal(err)
			}
			if err := e.Reset(pos); err != nil {
				t.Fatal(err)
			}
			move, err := ParseUCIMove(pos, "c2c3")
			if err != nil || n.contextAt(C2, White) == n.contextAt(C3, White) {
				t.Fatalf("need a legal bucket-only king move: %v", err)
			}
			transition := e.mustPrepareMove(pos, move)
			ep, state, clock, legal := pos.MakeMove(move)
			if !legal {
				t.Fatal("illegal bucket-only king move")
			}
			want := make([]int32, 2*n.hidden)
			n.refresh(pos, want)
			// Any reread of the PP weights would now use different values.
			for i := range n.ngp2.pp3wide {
				n.ngp2.pp3wide[i] ^= 127
			}
			e.mustPushMadeMove(pos, transition, move, state, ep, clock)
			if got := e.nnue.at(1); !slices.Equal(got, want) {
				t.Fatal("bucket-only refresh did not retain the pawn contribution")
			}
		})
	}
}

func TestNGP2PP3WideIncremental(t *testing.T) {
	type testRun struct {
		name, path string
		extreme    bool
		games      int
	}
	runs := []testRun{{name: "compact", games: 4}, {name: "wide", extreme: true, games: 4}}
	if path := os.Getenv("PP3WIDE_NET"); path != "" {
		runs = append(runs, testRun{name: "trainer-stack", path: path, games: 360})
	}
	for _, run := range runs {
		t.Run(run.name, func(t *testing.T) {
			var n *NGNN1Network
			var err error
			if run.path == "" {
				n, err = ReadNGNN1(bytes.NewReader(pp3wideTestFile(run.extreme)))
			} else {
				n, err = LoadNGNN1(run.path)
			}
			if err != nil || !n.hasPP3Wide() || (run.path == "" && n.compactInput == run.extreme) {
				t.Fatalf("wrong network or accumulator path: %v", err)
			}
			pp3wideCheckTraces(t, n, run.games, run.path != "")
		})
	}
}

func pp3wideCheckTraces(t *testing.T, n *NGNN1Network, games int, writePanel bool) {
	t.Helper()
	seeds := []struct {
		fen    string
		prefix [4]string
	}{
		{"4k3/1p1p4/8/4P3/8/8/P4Ppp/R3K3 w Q - 0 1", [4]string{"e1c1", "d7d5", "e5d6", "h2h1"}},
		{"r3k3/p4pPP/8/8/4p3/8/1P1P4/4K3 b q - 0 1", [4]string{"e8c8", "d2d4", "e4d3", "h7h8"}},
	}
	type undo struct {
		move  Move
		ep    Square
		state PositionState
		clock uint8
	}
	var total, randomPlies, castles, epCount, promotions, mirrors, buckets, nulls int
	var pawnPushes, pawnCaptures, capturesOfPawns int
	var e, lazy *workerEvaluator
	fresh := ngnn1State{network: n}
	// Use a fresh wide rebuild with no Finny reuse as the per-ply oracle.
	wide := *n
	wide.compactInput = false
	fresh.network = &wide
	fresh.ensure(0)
	panel := make([]string, 0, 744)
	seen := make(map[string]bool)
	check := func(worker *workerEvaluator, pos *Position) {
		t.Helper()
		n.refresh(pos, fresh.frames[0].values)
		wantPSQT := &fresh.psqtStack[0]
		*wantPSQT = [2][ngp2Buckets]int32{}
		for p, color := range [...]Color{White, Black} {
			context := n.kingContext(pos, color)
			for square, piece := range pos.Board.mailbox {
				if validPiece(piece) {
					feature := context.feature(ngnn1Feature(piece, Square(square), color))
					ngp2UpdatePSQT(&wantPSQT[p], &n.ngp2.psqt[feature], 1)
				}
			}
		}
		if !slices.Equal(worker.nnue.at(worker.depth), fresh.at(0)) {
			t.Fatalf("FT mismatch at ply %d: %s", worker.depth, GenerateFEN(pos))
		}
		oracle := *worker
		oracle.nnue, oracle.depth = &fresh, 0
		if got, want := worker.searchStaticEval(pos), oracle.searchStaticEval(pos); got != want {
			t.Fatalf("ply %d search score = %d, want %d: %s", worker.depth, got, want, GenerateFEN(pos))
		}
		if got, want := worker.nnue.evaluatePosition(worker.depth, pos, n), fresh.evaluatePosition(0, pos, &wide); got != want {
			t.Fatalf("ply %d raw score = %d, want %d: %s", worker.depth, got, want, GenerateFEN(pos))
		}
		slot := worker.nnue.frames[worker.depth].slot
		if worker.nnue.psqtStack[slot] != fresh.psqtStack[0] {
			t.Fatalf("PSQT mismatch at ply %d: %s", worker.depth, GenerateFEN(pos))
		}
	}
	for game := 0; game < games; game++ {
		rng := rand.New(rand.NewSource(int64(20261208 + game)))
		seed := seeds[game%len(seeds)]
		pos, err := ParseFEN(seed.fen)
		if err != nil {
			t.Fatal(err)
		}
		if e == nil {
			e, lazy = pp3wideWorker(t, n, pos), pp3wideWorker(t, n, pos)
		} else {
			if err := e.Reset(pos); err != nil {
				t.Fatal(err)
			}
			if err := lazy.Reset(pos); err != nil {
				t.Fatal(err)
			}
		}
		check(e, pos)
		var coverage uint8
		var history []undo
		for ply := 0; ply < 40; ply++ {
			moves := GenerateLegalMoves(pos)
			if len(moves) == 0 {
				break
			}
			move := moves[rng.Intn(len(moves))]
			if ply < len(seed.prefix) {
				token := seed.prefix[ply]
				if ply == 3 {
					token += string("nbrq"[rng.Intn(4)])
				}
				move, err = ParseUCIMove(pos, token)
				if err != nil {
					t.Fatal(err)
				}
			}
			if ply >= len(seed.prefix) {
				randomPlies++
			}
			if move.MovingPiece().Type() == King {
				color := move.MovingPiece().Color()
				from, to := n.contextAt(move.Source(), color), n.contextAt(move.Destination(), color)
				if from.bucket != to.bucket && from.mirror == to.mirror {
					buckets++
				}
			}
			if move.MovingPiece().Type() == Pawn {
				if move.IsCapture() {
					pawnCaptures++
				} else if move.PromoType() == NoType {
					pawnPushes++
				}
			}
			if move.CapturedPiece().Type() == Pawn && !move.IsEnPassant() {
				capturesOfPawns++
			}
			if move.IsCastle() {
				castles++
				coverage |= 1
			}
			if move.IsEnPassant() {
				epCount++
				coverage |= 2
			}
			if move.PromoType() != NoType {
				promotions++
				coverage |= 4
			}
			if move.MovingPiece().Type() == King && (move.Source().File() >= FileE) != (move.Destination().File() >= FileE) {
				mirrors++
				coverage |= 8
			}
			transition, deferred := e.mustPrepareMove(pos, move), lazy.mustPrepareMove(pos, move)
			ep, state, clock, legal := pos.MakeMove(move)
			if !legal {
				t.Fatalf("generated illegal move: %s", move.ToString())
			}
			e.mustPushMadeMove(pos, transition, move, state, ep, clock)
			lazy.mustPushMadeMove(pos, deferred, move, state, ep, clock)
			history = append(history, undo{move, ep, state, clock})
			check(e, pos)
			if ply%7 == 5 {
				check(lazy, pos)
			}
			total++
			if ply%9 == 5 && !pos.IsInCheck() {
				null := lazy.mustPrepareNull(pos)
				old := pos.MakeNullMove()
				lazy.mustPushMadeNull(pos, null, old)
				check(lazy, pos)
				pos.UnMakeNullMove(old)
				lazy.mustPop()
				nulls++
			}
			if writePanel && len(panel) < 744 {
				fen := GenerateFEN(pos)
				key := strings.Join(strings.Fields(fen)[:2], " ")
				if !seen[key] {
					seen[key] = true
					panel = append(panel, fen)
				}
			}
		}
		if coverage != 15 {
			t.Fatalf("trace %d lacked a special move: coverage=%04b", game, coverage)
		}
		for i := len(history) - 1; i >= 0; i-- {
			u := history[i]
			pos.UnMakeMove(u.move, u.state, u.ep, u.clock)
			e.mustPop()
			lazy.mustPop()
			check(e, pos)
			check(lazy, pos)
		}
	}
	if writePanel && (randomPlies < 10000 ||
		min(castles, epCount, promotions, mirrors, buckets, pawnPushes, pawnCaptures, capturesOfPawns) == 0) {
		t.Fatalf("missing coverage: random=%d castles=%d EP=%d promotion=%d mirror=%d bucket-only=%d pawn-push=%d pawn-capture=%d capture-of-pawn=%d",
			randomPlies, castles, epCount, promotions, mirrors, buckets, pawnPushes, pawnCaptures, capturesOfPawns)
	}
	t.Logf("random legal plies=%d bucket-only crossings=%d", randomPlies, buckets)
	if writePanel {
		if len(panel) != 744 {
			t.Fatalf("expected 744 distinct generated positions, got %d", len(panel))
		}
		if path := os.Getenv("PP3WIDE_PANEL"); path != "" {
			if err := os.WriteFile(path, []byte(strings.Join(panel, "\n")+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Logf("%d seeded traces, %d forward plies with full FT/PSQT/eval parity plus undo: castle=%d EP=%d promotion=%d mirror=%d null=%d compact=%t",
		games, total, castles, epCount, promotions, mirrors, nulls, n.compactInput)
	t.Logf("pawn pushes=%d captures by pawns=%d ordinary captures of pawns=%d", pawnPushes, pawnCaptures, capturesOfPawns)
}
