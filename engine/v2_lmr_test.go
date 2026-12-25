package engine

import "testing"

const v2LMRTestFEN = "r3k3/pp6/8/8/8/8/6PP/4K2R w - - 0 1"

func v2LMRTestState(t *testing.T, depth int) (*Position, *SearchInfo, *v2State) {
	t.Helper()
	pos, info := newProbcutContractStateForFEN(t, v2LMRTestFEN, depth)
	s := info.history.v2state()
	s.prepare(info)
	return pos, info, s
}

func TestV2LMRCapNewDepth(t *testing.T) {
	setSearchOptionForTest(t, &v2LRPV, 4096)
	for _, option := range []int{0, 1} {
		setSearchOptionForTest(t, &v2LMRCapNewDepth, option)
		pos, info, s := v2LMRTestState(t, 3)
		probes, deeper := 0, 0
		s.lmrProbeObserver = func(_, _, newDepth, reduced, _ int) {
			probes++
			if reduced > newDepth {
				deeper++
			}
		}
		s.search(pos, info, 3, 0, -v2Inf, v2Inf, false)
		t.Logf("V2_LMRCapNewDepth=%d: %d probes, %d deeper than newDepth", option, probes, deeper)
		if probes == 0 || (deeper > 0) != (option == 0) {
			t.Fatalf("unexpected LMR depths with option %d", option)
		}
	}
}

func TestV2LMRCutNoTT(t *testing.T) {
	const depth, ply = 3, 1
	for _, tc := range []struct {
		name      string
		hasTTMove bool
		wantDelta int
	}{
		{"no TT move", false, 1024},
		{"TT move", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe := func(option int) int {
				setSearchOptionForTest(t, &v2LMRCutNoTT, option)
				pos, info, s := v2LMRTestState(t, depth)
				if tc.hasTTMove {
					move := adapterLegalMove(t, pos, "h2h3")
					info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), move, 0, 0, UpperBound, false)
				}
				moves, probeMove, reduction := 0, 0, 0
				info.evaluator.transitionObserver = func(_ *Position, evaluator *workerEvaluator) {
					if evaluator.evaluationDepth() == 1 {
						moves++
					}
				}
				s.lmrProbeObserver = func(currentPly, _, _, _, r int) {
					if currentPly == ply && probeMove == 0 {
						probeMove, reduction = moves, r
					}
				}
				s.search(pos, info, depth, ply, 1, 2, true)
				if info.Stopped || probeMove != 2 {
					t.Fatalf("V2_LMRCutNoTT=%d: stopped=%t, first probe on move %d", option, info.Stopped, probeMove)
				}
				return reduction
			}
			control, enabled := probe(0), probe(1024)
			t.Logf("move 2 reduction: default=%d, enabled=%d", control, enabled)
			if enabled-control != tc.wantDelta {
				t.Fatalf("reduction delta=%d, want %d", enabled-control, tc.wantDelta)
			}
		})
	}
}

func TestV2LMRAllNodeCap(t *testing.T) {
	setSearchOptionForTest(t, &v2IIRPVDepth, 0) // Keep the unreduced depth fixed for the LMR probe.
	const depth, ply, newDepth = 3, 1, 2
	setSearchOptionForTest(t, &v2AlphaRaise, 0)
	setSearchOptionForTest(t, &v2LRCut, 0)
	setSearchOptionForTest(t, &v2LRPV, 0)
	setSearchOptionForTest(t, &v2LRTTPv, 0)
	setSearchOptionForTest(t, &v2LRCheck, 0)
	setSearchOptionForTest(t, &v2LRQuietMul, 0)
	setSearchOptionForTest(t, &v2LRNoisyMul, 0)
	setSearchOptionForTest(t, &v2WinDistLMR, 0)
	for _, tc := range []struct {
		name                    string
		alpha, beta, reduction  int
		cutNode, capNewDepth    bool
		wantDefault, wantCapped int
	}{
		{"all node", 1, 2, -1500, false, false, newDepth + 1, newDepth},
		{"cut node", 1, 2, -1500, true, false, newDepth + 1, newDepth + 1},
		{"PV with best move", -1000, 1000, -2500, false, false, newDepth + 2, newDepth},
		{"PV before alpha raise", 1, 1000, -2500, false, false, newDepth + 2, newDepth + 1},
		{"tighter cap", 1, 1000, -2500, false, true, newDepth, newDepth},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setSearchOptionForTest(t, &v2LRQuietBase, tc.reduction)
			setSearchOptionForTest(t, &v2LRNoisyBase, tc.reduction)
			setSearchOptionForTest(t, &v2LMRCapNewDepth, b2i(tc.capNewDepth))
			for option, want := range []int{tc.wantDefault, tc.wantCapped} {
				setSearchOptionForTest(t, &v2LMRAllNodeCap, option)
				pos, info, s := v2LMRTestState(t, depth)
				moves, probeMove, probeDepth, probeReduction := 0, 0, 0, 0
				info.evaluator.transitionObserver = func(_ *Position, evaluator *workerEvaluator) {
					if evaluator.evaluationDepth() == 1 {
						moves++
					}
				}
				s.lmrProbeObserver = func(currentPly, _, unreduced, reduced, r int) {
					if currentPly == ply && probeMove == 0 {
						if unreduced != newDepth {
							t.Fatalf("unreduced depth=%d, want %d", unreduced, newDepth)
						}
						probeMove, probeDepth, probeReduction = moves, reduced, r
					}
				}
				s.search(pos, info, depth, ply, tc.alpha, tc.beta, tc.cutNode)
				t.Logf("V2_LMRAllNodeCap=%d: move %d, r=%d, probe depth=%d", option, probeMove, probeReduction, probeDepth)
				if info.Stopped || probeMove != 2 || probeReduction != tc.reduction || probeDepth != want {
					t.Fatalf("stopped=%t, want move 2 with r=%d and probe depth=%d", info.Stopped, tc.reduction, want)
				}
			}
		})
	}
}

func TestV2LMRPVExclusive(t *testing.T) {
	setSearchOptionForTest(t, &v2AlphaRaise, 0)
	goodBonus := v2LRTTPvGood
	firstReduction := func(option, alpha, beta, goodBonus int) int {
		setSearchOptionForTest(t, &v2LMRPVExclusive, option)
		setSearchOptionForTest(t, &v2LRTTPvGood, goodBonus)
		pos, info, s := v2LMRTestState(t, 3)
		move := adapterLegalMove(t, pos, "h2h3")
		info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), move, 120, 3, LowerBound, true)
		found, reduction := false, 0
		s.lmrProbeObserver = func(ply, _, _, _, r int) {
			if ply == 0 && !found {
				found, reduction = true, r
			}
		}
		s.search(pos, info, 3, 0, alpha, beta, false)
		if !found {
			t.Fatal("root did not reach an LMR probe")
		}
		return reduction
	}
	pvDelta := firstReduction(1, -1000, 1000, goodBonus) - firstReduction(0, -1000, 1000, goodBonus)
	nonPVDelta := firstReduction(1, 1000, 1001, goodBonus) - firstReduction(0, 1000, 1001, goodBonus)
	t.Logf("PV reduction delta=%d (V2_LRTTPv=%d), non-PV delta=%d", pvDelta, v2LRTTPv, nonPVDelta)
	if pvDelta != v2LRTTPv || nonPVDelta != 0 {
		t.Fatal("unexpected TT-PV reduction adjustment")
	}
	for _, option := range []int{0, 1} {
		delta := firstReduction(option, -1000, 1000, 0) - firstReduction(option, -1000, 1000, goodBonus)
		if delta != goodBonus {
			t.Fatalf("option %d: good TT-PV adjustment=%d, want %d", option, delta, goodBonus)
		}
		t.Logf("V2_LMRPVExclusive=%d: good TT-PV adjustment=%d", option, delta)
	}
}

func TestV2CutoffsReset(t *testing.T) {
	setSearchOptionForTest(t, &v2RFPDepth, 0)
	setSearchOptionForTest(t, &v2PCDepth, 6)
	setSearchOptionForTest(t, &v2NMPBase, 3)
	setSearchOptionForTest(t, &v2NMPStatBase, 0)
	const ply = 1
	for _, tc := range []struct{ option, childBeforeNull, childAtLoop int }{
		{0, 0, 1}, {1, 0, 0}, {2, 4, 5},
	} {
		setSearchOptionForTest(t, &v2CutoffsReset, tc.option)
		pos, info, s := v2LMRTestState(t, 5)
		rootHash := pos.Hash()
		// The parent admits a null move at beta=0. Black then cuts at beta=1,
		// so the null probe fails for White and White enters its move loop.
		info.evaluator.staticOracle = func(p *Position) int {
			if p.Hash() == rootHash {
				return 0
			}
			if p.Turn() == White {
				return -10
			}
			return 10
		}
		child, grandchild := s.fr(ply+1), s.fr(ply+2)
		child.cutoffs, grandchild.cutoffs = 4, 5
		beforeNull, atLoop, grandchildAtLoop := -1, -1, -1
		s.moveLoopObserver = func(currentPly int) {
			if currentPly == ply+1 && child.isNull {
				beforeNull = child.cutoffs
			}
			if currentPly == ply && atLoop == -1 {
				atLoop, grandchildAtLoop = child.cutoffs, grandchild.cutoffs
			}
		}
		s.search(pos, info, 5, ply, -1, 0, true)
		t.Logf("V2_CutoffsReset=%d: child before null moves=%d, child at parent move loop=%d, grandchild=%d",
			tc.option, beforeNull, atLoop, grandchildAtLoop)
		if beforeNull != tc.childBeforeNull || atLoop != tc.childAtLoop || grandchildAtLoop != 0 {
			t.Fatalf("unexpected cutoff counts with option %d", tc.option)
		}
	}
}

func TestV2PriorRedActual(t *testing.T) {
	setSearchOptionForTest(t, &v2Hindsight, 1)
	setSearchOptionForTest(t, &v2AlphaRaise, 0)
	setSearchOptionForTest(t, &v2LRQuietBase, 3072)
	for _, option := range []int{0, 1} {
		setSearchOptionForTest(t, &v2PriorRedActual, option)
		pos, info, s := v2LMRTestState(t, 3)
		raw, recorded := 0, 0
		s.lmrProbeObserver = func(ply, depth, newDepth, reduced, r int) {
			if ply == 0 && depth == 3 && newDepth == 2 && reduced == 1 && raw == 0 {
				raw, recorded = r, s.fr(ply+1).priorRed
			}
		}
		s.search(pos, info, 3, 0, 1000, 1001, false)
		want := raw
		if option == 1 {
			want = 1024
		}
		t.Logf("V2_PriorRedActual=%d: clamped to one ply, raw=%d, recorded=%d", option, raw, recorded)
		if raw < 3072 || recorded != want {
			t.Fatalf("wanted a raw reduction of at least 3072 and a recorded reduction of %d", want)
		}
	}
}
