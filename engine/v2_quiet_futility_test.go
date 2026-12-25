package engine

import (
	"fmt"
	"testing"
)

const v2PruningTestPly = 2

func newV2PruningTestNode(t *testing.T, depth, staticEval, childScore int) (*Position, *SearchInfo, *v2State, map[Move]bool) {
	t.Helper()
	const fen = "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1"
	pos, info := newProbcutContractStateForFEN(t, fen, depth)
	s := info.history.v2state()
	s.prepare(info)
	hash := pos.Hash()
	info.evaluator.staticOracle = func(*Position) int { return staticEval }
	first := adapterLegalMove(t, pos, "e2e3")
	// Supply a preferred first move without cutting off the node under test.
	// Its TT evaluation differs from the static evaluation used by futility.
	info.tt.Set(s.key(hash, pos.HalfMoveClock), first, 0, 0, Exact, false)
	searched := make(map[Move]bool)
	s.searchObserver = func(ply, depth, _, _ int) {
		if ply != v2PruningTestPly+1 {
			return
		}
		move := s.fr(ply).move
		searched[move] = true
		info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), EmptyMove, scoreToTT(-childScore, ply), int8(depth), Exact, false)
	}
	setSearchOptionForTest(t, &v2RazorBase, MATE_VALUE)
	setSearchOptionForTest(t, &v2RFPDepth, 0)
	setSearchOptionForTest(t, &v2PCDepth, 99)
	setSearchOptionForTest(t, &v2LMPBase, 64)
	return pos, info, s, searched
}

func TestV2QuietFutility(t *testing.T) {
	const depth = 3
	// Fix the reduction row so ordinary quiets have pruning depth two.
	row := &v2LMR[0][depth]
	saved := *row
	*row = [64]int32{}
	t.Cleanup(func() { *row = saved })
	setSearchOptionForTest(t, &v2FullLMRDepth, 0)
	setSearchOptionForTest(t, &v2LmrDepthHist, 8192)
	setSearchOptionForTest(t, &v2KillerBonus, 20000)
	setSearchOptionForTest(t, &v2ContHistPrune, 0)

	for _, tc := range []struct {
		name                    string
		mode, eval, best, alpha int
		killerException         int
		wantScore               int
		wantProbe, wantLater    bool
	}{
		{"wide below threshold", 1, 100, 74, 299, 0, 74, true, true},
		{"wide at threshold", 1, 100, 74, 300, 0, 300, false, true},
		{"narrow below threshold", 1, 100, 75, 254, 0, 75, true, true},
		{"narrow at threshold", 1, 100, 75, 255, 0, 255, false, true},
		{"losing mate keeps pruning disabled", 1, 100, -MATE_IN_MAX, 300, 0, -MATE_IN_MAX, true, true},
		{"mate-valued futility bound ignored", 1, MATE_IN_MAX - 1, 0, MATE_IN_MAX + 199, 0, 0, false, true},
		{"mode two stops quiet stage", 2, 100, 74, 300, 0, 74, false, false},
		{"mode two honors killer exception", 2, 100, 74, 300, 1, 74, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setSearchOptionForTest(t, &v2QuietFutV2, tc.mode)
			setSearchOptionForTest(t, &v2KillerFutSkip, tc.killerException)
			pos, info, s, searched := newV2PruningTestNode(t, depth, tc.eval, tc.best)
			probe := adapterLegalMove(t, pos, "d2d4")
			later := adapterLegalMove(t, pos, "g1f3")
			s.fr(v2PruningTestPly).killerStore = probe
			*s.mainEntryDirect(pos, pos.Turn(), later) = 16384
			score := s.search(pos, info, depth, v2PruningTestPly, tc.alpha, tc.alpha+1, false)
			t.Logf("score=%d probe searched=%t later quiet searched=%t", score, searched[probe], searched[later])
			first := adapterLegalMove(t, pos, "e2e3")
			if !searched[first] || score != tc.wantScore || searched[probe] != tc.wantProbe || searched[later] != tc.wantLater {
				t.Fatalf("want first move searched, score %d, probe=%t, later=%t", tc.wantScore, tc.wantProbe, tc.wantLater)
			}
		})
	}
}

func TestV2ContinuationHistoryPruning(t *testing.T) {
	const multiplier = 4165
	setSearchOptionForTest(t, &v2FutDepth, -1)
	setSearchOptionForTest(t, &v2ContHistPrune, 1)
	setSearchOptionForTest(t, &v2ContHistPruneMul, multiplier)
	for _, depth := range []int{3, 9} {
		t.Run(fmt.Sprintf("depth %d", depth), func(t *testing.T) {
			pos, info, s, searched := newV2PruningTestNode(t, depth, 0, 0)
			equal := adapterLegalMove(t, pos, "d2d4")
			below := adapterLegalMove(t, pos, "g1f3")
			s.fr(v2PruningTestPly).cont = new(v2ContTable)
			s.fr(v2PruningTestPly - 1).cont = new(v2ContTable)
			history := s.quietHistory(pos, v2PruningTestPly)
			entry := -int16(multiplier * depth / 3)
			for _, move := range []Move{equal, below} {
				pc, to := move.MovingPiece(), move.Destination()
				history.cont1[pc][to] = entry
				history.cont2[pc][to] = entry
				history.pawn[pc][to] = entry
			}
			history.pawn[below.MovingPiece()][below.Destination()]--
			s.search(pos, info, depth, v2PruningTestPly, 10, 11, false)
			t.Logf("threshold=%d: equality searched=%t one below searched=%t", -multiplier*depth, searched[equal], searched[below])
			if !searched[equal] || searched[below] {
				t.Fatal("want equality searched and one below pruned")
			}
		})
	}
}
