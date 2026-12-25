package engine

import (
	"fmt"
	"testing"
	"time"
)

func TestLateExtensionSearchesNonFirstCheck(t *testing.T) {
	for _, tc := range []struct {
		name, fen       string
		late, see, want int
	}{
		{"legacy scout", "4k3/7p/8/8/8/8/8/R3K3 w - - 0 1", 0, 0, 1},
		{"extended scout", "4k3/7p/8/8/8/8/8/R3K3 w - - 0 1", 1, 0, 2},
		{"SEE allows safe check", "4k3/7p/8/8/8/8/8/R3K3 w - - 0 1", 1, 1, 2},
		{"SEE declines losing check", "4k3/7p/2b5/8/8/8/8/R3K3 w - - 0 1", 1, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oldLate, oldSEE, oldToggles := LateExt, CheckExtSEE, SearchToggles
			t.Cleanup(func() { LateExt, CheckExtSEE, SearchToggles = oldLate, oldSEE, oldToggles })
			LateExt, CheckExtSEE = tc.late, tc.see
			SearchToggles.Futility, SearchToggles.LMP, SearchToggles.SEEPrune, SearchToggles.HistPrune = false, false, false, false
			pos, info := newProbcutContractStateForFEN(t, tc.fen, 2)
			check := adapterLegalMove(t, pos, "a1a8")
			seen := false
			info.scoutDepthObserver = func(move Move, ply, tried, depth int, isPV, givesCheck bool) {
				if ply != 0 || move != check {
					return
				}
				seen = true
				if tried < 2 || isPV || !givesCheck || depth != tc.want {
					t.Errorf("checking scout: legal index=%d PV=%v check=%v depth=%d, want depth=%d", tried, isPV, givesCheck, depth, tc.want)
				}
				t.Logf("%s, legal move %d, PV=%v, scout depth=%d", move.ToString(), tried, isPV, depth)
			}
			alphaBetaPV(pos, 2, 0, 9999, 10000, false, false, false, info)
			if !seen {
				t.Fatal("did not search the checking scout")
			}
		})
	}
}

func TestNodeCountOnceAtCap(t *testing.T) {
	old := NodeCountOnce
	t.Cleanup(func() { NodeCountOnce = old })
	NodeCountOnce = 1
	pos, info := newProbcutContractStateForFEN(t, "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1", 3)
	info.maxNodes = 71
	alphaBetaPV(pos, 3, 0, -INFINITY, INFINITY, true, true, false, info)
	if !info.Stopped || info.pendingChild || info.Nodes != 71 || info.LegalChildren != 71 || info.ChildPositionsEntered != 71 {
		t.Fatalf("nodes=%d children=%d entered=%d stopped=%v pending=%v", info.Nodes, info.LegalChildren, info.ChildPositionsEntered, info.Stopped, info.pendingChild)
	}
}

func TestNodeCountOnceCompletesIterationAtExactCap(t *testing.T) {
	useV1Search(t)
	setSearchOptionForTest(t, &NodeCountOnce, 1)
	search := func(depth int, budget uint64) (*SearchInfo, int) {
		t.Helper()
		searcher, err := NewSearchEngineWithHash(1)
		if err != nil {
			t.Fatal(err)
		}
		searcher.SetMaxNodes(budget)
		completed := 0
		info := searcher.SearchIterativeDeepeningWithCallback(controlTestPosition(t), depth, nil, func(info *SearchInfo) {
			completed = info.Depth
		})
		return info, completed
	}
	want, depth := search(1, 0)
	if depth != 1 || want.BestMove == EmptyMove || want.Nodes < 2 {
		t.Fatalf("uncapped depth-one search: depth=%d move=%v nodes=%d", depth, want.BestMove, want.Nodes)
	}
	for _, budget := range []uint64{want.Nodes - 1, want.Nodes, want.Nodes + 1} {
		got, completed := search(2, budget)
		if got.Nodes != budget || got.LegalChildren != budget || got.ChildPositionsEntered != budget || !got.Stopped {
			t.Fatalf("cap %d: nodes=%d children=%d entered=%d stopped=%v", budget, got.Nodes, got.LegalChildren, got.ChildPositionsEntered, got.Stopped)
		}
		if budget < want.Nodes {
			if completed != 0 || got.BestMove != EmptyMove {
				t.Fatalf("cap %d: depth=%d move=%v without enough nodes", budget, completed, got.BestMove)
			}
			continue
		}
		if completed != depth || got.BestMove != want.BestMove || got.BestScore != want.BestScore {
			t.Fatalf("cap %d: depth=%d move=%v score=%d, want depth=%d move=%v score=%d",
				budget, completed, got.BestMove, got.BestScore, depth, want.BestMove, want.BestScore)
		}
	}
}

func TestNodeCountOnceClockCadence(t *testing.T) {
	old := NodeCountOnce
	t.Cleanup(func() { NodeCountOnce = old })
	NodeCountOnce = 1
	tm := NewTimeManager()
	tm.timeControl = TimePerMove
	tm.allocatedTime = time.Nanosecond
	tm.startTime = time.Now().Add(-time.Second)
	tm.checkCounter = 1023
	info := &SearchInfo{TimeManager: tm, Nodes: 1023}
	if info.checkSearchTime(0, timeCheckActiveSearch) {
		t.Fatal("legacy call counter triggered a deadline before 1024 nodes")
	}
	info.Nodes++
	if !info.checkSearchTime(0, timeCheckActiveSearch) || tm.checkCounter != 1023 {
		t.Fatal("corrected node count did not trigger the deadline")
	}
}

func TestNodeCountOnceProtectsFirstIteration(t *testing.T) {
	setSearchOptionForTest(t, &NodeCountOnce, 1)
	start := time.Unix(123, 0)
	for _, tc := range []struct {
		name    string
		elapsed time.Duration
		depth   int
		reason  searchTerminationReason
	}{
		{"soft target", 2 * time.Second, 1, searchTerminationSoftAdmission},
		// The default (v2) search always completes depth 1, which takes microseconds; the hard deadline stops depth 2.
		{"hard deadline", 4 * time.Second, 1, searchTerminationHardDeadline},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clock := &terminationObserverClock{now: start.Add(tc.elapsed)}
			var observer searchTerminationObserver
			tm := configuredObserverTournament(clock, &observer)
			tm.startTime = start
			searcher, err := NewSearchEngineWithHash(1)
			if err != nil {
				t.Fatal(err)
			}
			completed := 0
			info := searcher.SearchIterativeDeepeningWithCallback(controlTestPosition(t), 2, tm, func(info *SearchInfo) {
				completed = info.Depth
			})
			if !info.Stopped || completed != tc.depth || observer.FirstReason != tc.reason {
				t.Fatalf("completed depth=%d want=%d, stop=%v reason=%s want=%s", completed, tc.depth, info.Stopped, observer.FirstReason, tc.reason)
			}
		})
	}
}

func TestFailSoftNullVerificationBounds(t *testing.T) {
	for _, tc := range []struct{ null, verified, want int }{
		{190, 140, 140}, {140, 190, 140}, {MATE_VALUE - 20, MATE_VALUE - 21, 100},
	} {
		t.Run(fmt.Sprintf("null %d verified %d", tc.null, tc.verified), func(t *testing.T) {
			pos, info := wave2NullState(t)
			old := FailSoft
			t.Cleanup(func() { FailSoft = old })
			FailSoft = 1
			info.nullSearch = func(_ *Position, _, ply, _, _ int, _, _, _ bool, _ *SearchInfo) int {
				if ply == 1 {
					return -tc.null
				}
				return tc.verified
			}
			if got := alphaBetaPV(pos, 8, 0, 99, 100, false, true, true, info); got != tc.want || info.NullVerifyCutoffs != 1 {
				t.Fatalf("score=%d want=%d verify cutoffs=%d", got, tc.want, info.NullVerifyCutoffs)
			}
		})
	}
}

func TestFailSoftQuiescenceBounds(t *testing.T) {
	old := FailSoft
	t.Cleanup(func() { FailSoft = old })
	FailSoft = 1
	t.Run("stand pat", func(t *testing.T) {
		pos, info := qstaticFixture(t, "4k3/8/8/8/8/8/4P3/4K3 w - - 0 1")
		want := info.history.correctedStandPat(pos, info.evaluator)
		if got := quiescence(pos, want-2, want-1, 3, info); got != want || info.QStandPatCuts != 1 {
			t.Fatalf("stand-pat score=%d, want=%d, cuts=%d", got, want, info.QStandPatCuts)
		}
	})
	t.Run("checking evasion", func(t *testing.T) {
		pos, info := qstaticFixture(t, "7k/6p1/5KQ1/8/8/8/8/8 w - - 0 1")
		if got := quiescence(pos, 899, 900, 3, info); got != MATE_VALUE-4 || info.QBetaCutoffs != 1 || info.QSearchTTStores != 0 {
			t.Fatalf("evasion score=%d cutoffs=%d stores=%d", got, info.QBetaCutoffs, info.QSearchTTStores)
		}
	})
	t.Run("mate capture and TT distance", func(t *testing.T) {
		pos, info := qstaticFixture(t, "7k/5Kp1/6Q1/8/8/8/8/8 w - - 0 1")
		beta := info.history.correctedStandPat(pos, info.evaluator) + 1
		want := MATE_VALUE - 4
		got := quiescence(pos, beta-1, beta, 3, info)
		move, raw, depth, bound, hit, _ := info.tt.Get(pos.Hash())
		if got != want || !hit || bound != LowerBound || depth != 0 || move.ToString() != "g6g7" || scoreFromTT(raw, 3) != want {
			t.Fatalf("score=%d want=%d beta=%d TT=%v %d %d %v hit=%v stores=%d qcuts=%d W2QChecks=%d", got, want, beta, move, raw, depth, bound, hit, info.QSearchTTStores, info.QBetaCutoffs, W2QChecks)
		}
		if got := quiescence(pos, beta-1, beta, 5, info); got != MATE_VALUE-6 || info.QTTCutoffs != 1 {
			t.Fatalf("mate TT at new ply score=%d cutoffs=%d", got, info.QTTCutoffs)
		}
	})
}

func TestProbCutV2LowerBound(t *testing.T) {
	oldProbCut, oldFailSoft, oldRFP := ProbCutV2, FailSoft, SearchToggles.RFP
	t.Cleanup(func() { ProbCutV2, FailSoft, SearchToggles.RFP = oldProbCut, oldFailSoft, oldRFP })
	ProbCutV2, FailSoft, SearchToggles.RFP = 1, 1, false
	const depth, ply, beta = 5, 2, 0
	for _, tc := range []struct {
		name, fen string
		wantCut   bool
	}{
		{"queen capture crosses SEE margin", "4k3/q7/8/8/8/8/8/R3K3 w - - 0 1", true},
		{"pawn capture misses SEE margin", probcutContractFEN, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pos, info := newProbcutContractStateForFEN(t, tc.fen, depth)
			root := pos.Hash()
			info.evaluator.staticOracle = func(p *Position) int {
				if p.Hash() == root {
					return 0
				}
				if p.Turn() == Black {
					return -450
				}
				return 450
			}
			got := alphaBetaPV(pos, depth, ply, beta-1, beta, false, false, false, info)
			if !tc.wantCut {
				if info.ProbcutPrunes != 0 {
					t.Fatal("ProbCut accepted a capture below the SEE margin")
				}
				return
			}
			move, raw, storedDepth, bound, hit, _ := info.tt.Get(root)
			if got != 450 || info.ProbcutPrunes != 1 || !hit || bound != LowerBound || storedDepth != depth-3 || move.ToString() != "a1a7" || scoreFromTT(raw, ply) != got {
				t.Fatalf("score=%d cutoffs=%d TT=%s %d %d %v hit=%v", got, info.ProbcutPrunes, move.ToString(), raw, storedDepth, bound, hit)
			}
			children := info.LegalChildren
			if cached := alphaBetaPV(pos, depth, ply, beta-1, beta, false, false, false, info); cached != got || info.ProbcutPrunes != 2 || info.LegalChildren != children {
				t.Fatalf("TT cutoff score=%d cutoffs=%d new children=%d", cached, info.ProbcutPrunes, info.LegalChildren-children)
			}
		})
	}
}
