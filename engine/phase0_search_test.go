package engine

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// Run the ordinary short suite under one opt-in policy when requested.
func TestMain(m *testing.M) {
	if setting := os.Getenv("NGN_TEST_SEARCH_OPTION"); setting != "" {
		name, value, ok := strings.Cut(setting, "=")
		switch name {
		case "CorrBoundGuard", "NNUERule50", "EvalStackRaw", "TTRule50Guard", "QPVTTCut", "QNoStalemate", "RepSnapshot":
		default:
			ok = false
		}
		if !ok || !setTunableParam(name, value) {
			fmt.Fprintln(os.Stderr, "invalid test search option", setting)
			os.Exit(2)
		}
		fmt.Fprintln(os.Stderr, "test search option", setting)
	}
	os.Exit(m.Run())
}

func TestPhase0CorrectionBounds(t *testing.T) {
	setSearchOptionForTest(t, &T1104CorrMore, 1)
	pos, info := qstaticFixture(t, "4k3/8/8/8/8/8/4P3/4K3 w - - 0 1")
	quiet := NewMove(0, 1, WhiteRook, NoPiece, NoType, 0)
	promotion := NewMove(48, 56, WhitePawn, NoPiece, Queen, 0)
	for _, tc := range []struct {
		name                      string
		option, score, beta, diff int
		move                      Move
		bound                     NodeType
		suppressed                uint64
	}{
		{"legacy fail-low up", 0, 80, 100, 80, quiet, UpperBound, 0},
		{"guarded fail-low up", 1, 80, 100, 0, quiet, UpperBound, 1},
		{"guarded fail-low down", 1, -80, 100, -80, quiet, UpperBound, 0},
		{"guarded exact up", 1, 80, 100, 80, quiet, Exact, 0},
		{"guarded fail-high up", 1, 80, 60, 80, quiet, LowerBound, 0},
		{"guarded fail-high mate", 1, MATE_VALUE - 3, 60, 0, quiet, LowerBound, 1},
		{"guarded fail-low mate", 1, -MATE_VALUE + 3, 60, 0, quiet, UpperBound, 1},
		{"guarded quiet promotion", 1, 80, 60, 0, promotion, LowerBound, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setSearchOptionForTest(t, &CorrBoundGuard, tc.option)
			info.history = &workerHistory{}
			info.CorrectionUpdates = [LowerBound + 1][2]uint64{}
			info.CorrectionSuppressed = 0
			info.updateCorrections(pos, quiet, 0, 0, 0, 0, tc.score, tc.beta, 8, tc.move, false, tc.bound)
			h := info.history
			for name, got := range map[string]int{
				"pawn": h.pawnCorrectionHistory[White][0], "non-pawn": h.nonPawnCorrectionHistory[White][0],
				"minor": h.minorCorrectionHistory[White][0], "major": h.majorCorrectionHistory[White][majorCorrectionIndex(pos)],
				"continuation": h.continuationCorrectionHistory[White][quiet.MovingPiece()][quiet.Destination()],
			} {
				if got != tc.diff {
					t.Errorf("%s update = %d, want %d", name, got, tc.diff)
				}
			}
			var want [LowerBound + 1][2]uint64
			if tc.diff < 0 {
				want[tc.bound][0] = 1
			} else if tc.diff > 0 {
				want[tc.bound][1] = 1
			}
			if info.CorrectionSuppressed != tc.suppressed || info.CorrectionUpdates != want {
				t.Errorf("counter mismatch, updates %v suppressed %d", info.CorrectionUpdates, info.CorrectionSuppressed)
			}
		})
	}
}

func TestPhase0NNUERule50Cache(t *testing.T) {
	const fen = "4k3/8/8/8/8/8/4P3/4K3 w - - 0 1"
	setSearchOptionForTest(t, &NNUERule50, 1)
	setSearchOptionForTest(t, &QPVTTCut, 0)
	setSearchOptionForTest(t, &W2QChecks, 0)
	net := ngnn1TestNetwork(t, 16, false)
	clear(net.output)
	net.outputBias = 20000
	for _, order := range [][2]uint8{{0, 80}, {80, 0}} {
		pos, info := qstaticFixture(t, fen)
		info.evaluator = ngnn1NewWorker(t, net, pos)
		hash := pos.Hash()
		full := info.evaluator.SearchSTM(pos)
		if full == 0 {
			t.Fatal("fixture needs a nonzero score")
		}
		for i, clock := range order {
			pos.HalfMoveClock = clock
			if pos.Hash() != hash {
				t.Fatal("fixture changed the board hash")
			}
			want := full * (FiftyMoveDampBudget - int(clock)) / FiftyMoveDampBudget
			if got := info.evaluator.searchStaticEval(pos); got != want {
				t.Errorf("clock %d after order %v: eval %d, want %d", clock, order, got, want)
			}
			if got := quiescence(pos, -INFINITY, INFINITY, 1, info); got != want || info.QTTCutoffs != 0 {
				t.Fatalf("clock %d after order %v: qsearch=%d cutoffs=%d, want %d and no cutoff", clock, order, got, info.QTTCutoffs, want)
			}
			if i == 0 {
				key := searchTTKey(hash, clock, info.evaluator.Identity().usesNNUEClockDamping())
				info.tt.Set(key, EmptyMove, scoreToTT(want, 1), 4, Exact, false)
				if got := quiescence(pos, -INFINITY, INFINITY, 1, info); got != want || info.QTTCutoffs != 1 {
					t.Fatal("same-clock entry must be usable")
				}
				info.QTTCutoffs = 0
			}
		}
	}
}

func TestPhase0RepSnapshot(t *testing.T) {
	pos := newUCIStartingPosition()
	var repeated uint64
	for _, coord := range strings.Fields("g1f3 g8f6 f3g1 f6g8 g1f3 g8f6 f3g1 f6g8") {
		move := requireCoordinateMove(t, pos, coord)
		if _, _, _, ok := pos.GameMakeMove(move); !ok {
			t.Fatal("illegal fixture move", coord)
		}
		if coord == "g1f3" {
			repeated = pos.Hash()
		}
	}
	if repeated == pos.Hash() || pos.Positions[repeated] != 2 {
		t.Fatal("fixture must contain two prior occurrences away from the root")
	}
	var iterative, fixed [2]*SearchInfo
	for option := 0; option <= 1; option++ {
		setSearchOptionForTest(t, &RepSnapshot, option)
		info := &SearchInfo{}
		info.snapshotGameRepetitions(pos)
		if score, drawn := searchDrawScore(pos, 1, repeated, info); !drawn || score != 0 {
			t.Fatalf("option %d: missed pre-root draw", option)
		}
		if _, drawn := searchDrawScore(pos, int(pos.HalfMoveClock)+1, repeated, info); drawn {
			t.Fatalf("option %d: used pre-root history across irreversible move", option)
		}
		searcher, err := NewSearchEngineWithHash(1)
		if err != nil {
			t.Fatal(err)
		}
		iterative[option] = searcher.Search(pos, 4)
		searcher.NewGame()
		fixed[option] = searcher.SearchFixed(pos, 4, nil)
	}
	for _, results := range [][2]*SearchInfo{iterative, fixed} {
		a, b := results[0], results[1]
		if a.Nodes != b.Nodes || a.BestMove != b.BestMove || a.BestScore != b.BestScore || a.Depth != b.Depth {
			t.Fatalf("snapshot changed result: %v/%d/%d/%d vs %v/%d/%d/%d", a.BestMove, a.BestScore, a.Depth, a.Nodes, b.BestMove, b.BestScore, b.Depth, b.Nodes)
		}
	}
}

func requireCoordinateMove(t *testing.T, pos *Position, coord string) Move {
	t.Helper()
	for _, move := range GenerateLegalMoves(pos) {
		if move.ToString() == coord {
			return move
		}
	}
	t.Fatalf("no legal move %s", coord)
	return EmptyMove
}

func TestPhase0QPVTTCut(t *testing.T) {
	setSearchOptionForTest(t, &W2QChecks, 0)
	for option := 0; option <= 1; option++ {
		setSearchOptionForTest(t, &QPVTTCut, option)
		pos, info := qstaticFixture(t, "4k3/8/8/8/8/8/4P3/4K3 w - - 0 1")
		const ply, exact = 3, 1234
		info.tt.Set(pos.Hash(), EmptyMove, scoreToTT(exact, ply), 4, Exact, true)
		want, cuts := exact, uint64(1)
		if option != 0 {
			want, cuts = info.evaluator.SearchSTM(pos), 0
		}
		if got := quiescence(pos, -INFINITY, INFINITY, ply, info); got != want || info.QTTCutoffs != cuts || info.QNodes != uint64(option) {
			t.Fatalf("option %d: score=%d cutoffs=%d qnodes=%d, want %d/%d/%d", option, got, info.QTTCutoffs, info.QNodes, want, cuts, option)
		}
		if got := quiescence(pos, exact-1, exact, ply, info); got != exact || info.QTTCutoffs != cuts+1 {
			t.Fatalf("option %d: null-window exact hit must still cut", option)
		}
	}
}

func TestPhase0QPVTTCutStandPat(t *testing.T) {
	setSearchOptionForTest(t, &QPVTTCut, 1)
	setSearchOptionForTest(t, &W2QChecks, 0)
	const fen = "4k3/8/8/8/8/3p4/4P3/4K3 w - - 80 1"
	const ply, alpha, beta = 1, -100, 100
	for _, seed := range []bool{false, true} {
		pos, info := qstaticFixture(t, fen)
		info.evaluator.staticOracle = func(*Position) int { return 0 }
		if seed {
			capture := requireCoordinateMove(t, pos, "e2d3")
			info.tt.Set(pos.Hash(), capture, scoreToTT(beta+100, ply), 0, LowerBound, false)
		}
		if got := quiescence(pos, alpha, beta, ply, info); got != 0 || info.QNodes < 2 || info.QTTCutoffs != 0 {
			t.Errorf("seed=%v: score=%d qnodes=%d TT cuts=%d stand-pat cuts=%d, want score 0 and a searched capture", seed, got, info.QNodes, info.QTTCutoffs, info.QStandPatCuts)
		}
	}
}

func TestPhase0EvalStackRaw(t *testing.T) {
	for option := 0; option <= 1; option++ {
		setSearchOptionForTest(t, &EvalStackRaw, option)
		pos, info := qstaticFixture(t, "4k3/8/8/8/8/8/4P3/4K3 w - - 0 1")
		info.evaluator.staticOracle = func(*Position) int { return 0 }
		info.StaticEvalStack[0], info.alternateEvalStack[0] = 10, 10
		const ply, refined = 2, 50
		info.tt.Set(pos.Hash(), EmptyMove, scoreToTT(refined, ply), 4, Exact, true)
		alphaBetaPV(pos, 1, ply, -INFINITY, INFINITY, true, false, false, info)
		want := refined * (1 - option)
		if got := info.StaticEvalStack[ply]; got != want || info.ImprovingDifferences != 1 {
			t.Fatalf("option %d: stack=%d differences=%d, want %d/1", option, got, info.ImprovingDifferences, want)
		}
	}
}

func TestPhase0TTRule50Guard(t *testing.T) {
	for _, tc := range []struct {
		threshold  int
		clock      uint8
		wantCutoff bool
	}{{0, 80, true}, {80, 79, true}, {80, 80, false}, {80, 99, false}} {
		setSearchOptionForTest(t, &TTRule50Guard, tc.threshold)
		pos, info := qstaticFixture(t, "4k3/8/8/8/8/8/4P3/4K3 w - - 0 1")
		pos.HalfMoveClock = tc.clock
		move := requireCoordinateMove(t, pos, "e2e3")
		info.tt.Set(pos.Hash(), move, scoreToTT(10, 1), 6, Exact, true)
		alphaBetaPV(pos, 1, 1, -INFINITY, INFINITY, false, false, false, info)
		if cut := info.MoveLoopNodes == 0; cut != tc.wantCutoff || (!cut && info.TTMoveListed != 1) {
			t.Fatalf("threshold %d clock %d: cut=%v, tt move listed=%d", tc.threshold, tc.clock, cut, info.TTMoveListed)
		}
	}
}

func TestPhase0TTRule50GuardReverseFutility(t *testing.T) {
	const fen = "4k3/8/8/8/8/3p4/4P3/4K3 w - - 80 1"
	const ply, alpha, beta = 1, 99, 100
	for _, tc := range []struct {
		threshold, clock int
		wantPrune        bool
	}{{0, 80, true}, {80, 79, true}, {80, 80, false}, {80, 99, false}} {
		setSearchOptionForTest(t, &TTRule50Guard, tc.threshold)
		pos, info := qstaticFixture(t, fen)
		pos.HalfMoveClock = uint8(tc.clock)
		info.evaluator.staticOracle = func(*Position) int { return 0 }
		capture := requireCoordinateMove(t, pos, "e2d3")
		// A shallow bound cannot take the direct TT cutoff at depth one.
		info.tt.Set(pos.Hash(), capture, scoreToTT(1234, ply), 0, LowerBound, false)
		got := alphaBetaPV(pos, 1, ply, alpha, beta, false, false, false, info)
		if info.TTCutoffs != 0 || (info.RFPPrunes != 0) != tc.wantPrune || (got >= beta) != tc.wantPrune {
			t.Errorf("threshold=%d clock=%d: score=%d TT cuts=%d RFP prunes=%d, want RFP prune=%v", tc.threshold, tc.clock, got, info.TTCutoffs, info.RFPPrunes, tc.wantPrune)
		}
		if !tc.wantPrune && (info.MoveLoopNodes == 0 || info.TTMoveListed != 1) {
			t.Errorf("threshold=%d clock=%d: move-loop nodes=%d TT moves listed=%d, want search with the TT move", tc.threshold, tc.clock, info.MoveLoopNodes, info.TTMoveListed)
		}
	}
}

func TestPhase0TTRule50GuardRazor(t *testing.T) {
	const fen = "4k3/8/8/8/8/3q4/4P3/4K3 w - - 80 1"
	const ply, alpha, beta = 1, 400, 401
	setSearchOptionForTest(t, &razor, 1)
	setSearchOptionForTest(t, &W2QChecks, 0)
	for _, tc := range []struct {
		threshold, clock int
		wantCutoff       bool
	}{{0, 80, true}, {80, 79, true}, {80, 80, false}, {80, 99, false}} {
		setSearchOptionForTest(t, &TTRule50Guard, tc.threshold)
		pos, info := qstaticFixture(t, fen)
		pos.HalfMoveClock = uint8(tc.clock)
		info.evaluator.staticOracle = func(p *Position) int {
			if p.Turn() == Black {
				return -700
			}
			return 0
		}
		capture := requireCoordinateMove(t, pos, "e2d3")
		// A depth-zero upper bound can fail low in Razor's qsearch only.
		info.tt.Set(pos.Hash(), capture, scoreToTT(-1000, ply), 0, UpperBound, false)
		got := alphaBetaPV(pos, 1, ply, alpha, beta, false, false, false, info)
		if tc.wantCutoff {
			if got != -1000 || info.QTTCutoffs != 1 || info.MoveLoopNodes != 0 {
				t.Errorf("threshold=%d clock=%d: score=%d q-TT cutoffs=%d move-loop nodes=%d, want cached fail-low",
					tc.threshold, tc.clock, got, info.QTTCutoffs, info.MoveLoopNodes)
			}
		} else if got < beta || info.QBetaCutoffs == 0 || info.MoveLoopNodes == 0 || info.TTMoveListed != 1 {
			t.Errorf("threshold=%d clock=%d: score=%d q beta cutoffs=%d move-loop nodes=%d TT moves listed=%d, want Razor and main search to try the capture",
				tc.threshold, tc.clock, got, info.QBetaCutoffs, info.MoveLoopNodes, info.TTMoveListed)
		}
	}
}

func TestPhase0QStalemateProbe(t *testing.T) {
	for option := 0; option <= 1; option++ {
		setSearchOptionForTest(t, &QNoStalemate, option)
		pos, info := qstaticFixture(t, "7k/5K2/6Q1/8/8/8/8/8 b - - 0 1")
		want, probes := 0, uint64(1-option)
		if option != 0 {
			want = info.evaluator.SearchSTM(pos)
		}
		if got := quiescence(pos, -INFINITY, INFINITY, 1, info); got != want || info.QStalemateProbes != probes || info.QStalemates != probes {
			t.Fatalf("option %d: score=%d probes=%d stalemates=%d, want %d/%d/%d", option, got, info.QStalemateProbes, info.QStalemates, want, probes, probes)
		}
	}
}
