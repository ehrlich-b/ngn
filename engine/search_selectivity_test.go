package engine

import "testing"

func TestNullSelectivity(t *testing.T) {
	originalSearchOptions(t)
	oldAll, oldSurplus, oldVerify, oldIIR := nmpAllNodes, nmpSurplus, nmpVerifyDepth, iirV2
	t.Cleanup(func() { nmpAllNodes, nmpSurplus, nmpVerifyDepth, iirV2 = oldAll, oldSurplus, oldVerify, oldIIR })

	for _, tc := range []struct {
		name                        string
		all, surplus, iir, depth    int
		pawnOnly, pv, cut           bool
		wantTries, wantVerification uint64
	}{
		{name: "legacy all node", depth: 13},
		{name: "enabled all node", all: 1, depth: 13, wantTries: 1},
		{name: "PV excluded", all: 1, depth: 13, pv: true},
		{name: "pawn ending excluded", all: 1, surplus: 1, depth: 14, cut: true, pawnOnly: true},
		{name: "surplus below verification depth", surplus: 1, depth: 13, cut: true, wantTries: 1},
		{name: "surplus verifies without W2", surplus: 1, depth: 14, cut: true, wantTries: 1, wantVerification: 1},
		{name: "IIR keeps null verification eligible", surplus: 1, iir: 1, depth: 14, cut: true, wantTries: 1, wantVerification: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pos, info := wave2NullState(t)
			nmpAllNodes, nmpSurplus, nmpVerifyDepth, iirV2 = tc.all, tc.surplus, 14, tc.iir
			W2NullVerify = 0
			if tc.pawnOnly {
				pos, info = newProbcutContractStateForFEN(t, "8/8/4k3/4p3/4P3/8/4K3/8 w - - 0 1", tc.depth)
				SearchToggles.RFP, SearchToggles.Probcut, SearchToggles.IID = false, false, false
			}
			info.evaluator.staticOracle = func(*Position) int { return 900 }
			before := snapshotPVPosition(pos)
			info.nullSearch = func(_ *Position, depth, ply, alpha, beta int, pv, canNull, cut bool, s *SearchInfo) int {
				if s.nullVerification {
					if depth != tc.depth-NULL_MOVE_R || ply != 2 || canNull {
						t.Fatalf("unexpected verification depth=%d ply=%d canNull=%t", depth, ply, canNull)
					}
					return beta
				}
				effectiveDepth := tc.depth - tc.iir
				want := effectiveDepth - NULL_MOVE_R - tuneNullMoveOffset - effectiveDepth*100/tuneNullMoveDepthDivisor
				if tc.surplus != 0 {
					want -= min(nmpSurplusCap, (900-100)/nmpSurplusDivisor)
				}
				if depth != max(want, 0) || ply != 3 || pv || canNull || cut == tc.cut {
					t.Fatalf("unexpected null child depth=%d ply=%d pv=%t canNull=%t cut=%t", depth, ply, pv, canNull, cut)
				}
				return alpha
			}
			info.maxNodes = 1 // Stop the ordinary search once a guard rejects the root null move.
			score := alphaBetaPV(pos, tc.depth, 2, 99, 100, tc.pv, true, tc.cut, info)
			if info.NullMoveTries != tc.wantTries || info.NullVerifySearches != tc.wantVerification {
				t.Fatalf("null tries=%d verifies=%d", info.NullMoveTries, info.NullVerifySearches)
			}
			if tc.iir != 0 && info.IIRReductions != 1 {
				t.Fatalf("IIR reductions=%d, want 1", info.IIRReductions)
			}
			if tc.wantTries != 0 && score != 100 {
				t.Fatalf("null cutoff=%d, want beta=100", score)
			}
			assertPVPositionRestored(t, pos, before)
		})
	}
}

func TestRazorSamePositionVerification(t *testing.T) {
	originalSearchOptions(t)
	old := razor
	razor = 1
	t.Cleanup(func() { razor = old })
	for _, tc := range []struct {
		name        string
		alpha, beta int
		wantRazor   bool
	}{
		{name: "ordinary window", alpha: -1, beta: 0, wantRazor: true},
		{name: "beta at mate threshold", alpha: MATE_IN_MAX - 1, beta: MATE_IN_MAX},
		{name: "alpha in mate band", alpha: MATE_IN_MAX, beta: MATE_IN_MAX + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pos, info := newProbcutContractStateForFEN(t, "8/8/8/8/8/4k3/8/4K2R w - - 8 1", 1)
			info.evaluator.staticOracle = func(*Position) int { return -800 }
			before := snapshotPVPosition(pos)
			score := alphaBetaPV(pos, 1, 1, tc.alpha, tc.beta, false, true, false, info)
			if score > tc.alpha || info.QNodes == 0 || (info.MoveLoopNodes == 0) != tc.wantRazor || info.RepStackLen != 0 {
				t.Fatalf("razor verification score=%d qnodes=%d move loops=%d repetition length=%d",
					score, info.QNodes, info.MoveLoopNodes, info.RepStackLen)
			}
			assertPVPositionRestored(t, pos, before)
		})
	}
}

func TestRFPAdmissionAfterParentReduction(t *testing.T) {
	originalSearchOptions(t)
	oldIIR, oldRazor := iirV2, razor
	oldToggles := SearchToggles
	t.Cleanup(func() {
		iirV2, razor = oldIIR, oldRazor
		SearchToggles = oldToggles
	})
	const beta = 100
	margin := REVERSE_FUTILITY_MARGIN * tuneRFPMaxDepth
	for _, tc := range []struct {
		name          string
		iir, razor    int
		incomingDepth int
		staticEval    int
		wantRFP       bool
	}{
		{name: "default honors parent reduction", incomingDepth: tuneRFPMaxDepth, staticEval: beta + margin, wantRFP: true},
		{name: "IIRv2 honors parent reduction", iir: 1, incomingDepth: tuneRFPMaxDepth, staticEval: beta + margin, wantRFP: true},
		{name: "Razor honors parent reduction", razor: 1, incomingDepth: tuneRFPMaxDepth, staticEval: beta + margin, wantRFP: true},
		{name: "IIRv2 preserves incoming depth limit", iir: 1, incomingDepth: tuneRFPMaxDepth + 1, staticEval: beta + margin},
		{name: "default rejects cutoff below margin", incomingDepth: tuneRFPMaxDepth, staticEval: beta + margin - REVERSE_FUTILITY_MARGIN},
		{name: "IIRv2 rejects cutoff below incoming margin", iir: 1, incomingDepth: tuneRFPMaxDepth, staticEval: beta + margin - REVERSE_FUTILITY_MARGIN},
	} {
		t.Run(tc.name, func(t *testing.T) {
			iirV2, razor = tc.iir, tc.razor
			pos, info := newProbcutContractStateForFEN(t, "8/8/8/8/8/4k3/8/4K2R w - - 8 1", tuneRFPMaxDepth+3)
			SearchToggles.NullMove, SearchToggles.Probcut = false, false
			info.evaluator.staticOracle = func(*Position) int { return tc.staticEval }
			info.maxNodes = 1
			score := alphaBetaPV(pos, tc.incomingDepth, 1, beta-1, beta, false, true, true, info)
			if gotRFP := info.MoveLoopNodes == 0; gotRFP != tc.wantRFP || info.IIRReductions != uint64(tc.iir) {
				t.Fatalf("reverse futility=%t, want %t; IIR reductions=%d, want %d",
					gotRFP, tc.wantRFP, info.IIRReductions, tc.iir)
			}
			if tc.wantRFP && score != beta {
				t.Fatalf("reverse futility returned %d, want %d", score, beta)
			}
		})
	}
}

func TestNullSelectivityMateWindow(t *testing.T) {
	originalSearchOptions(t)
	oldAll, oldSurplus := nmpAllNodes, nmpSurplus
	t.Cleanup(func() { nmpAllNodes, nmpSurplus = oldAll, oldSurplus })
	W2NullVerify = 0
	for _, options := range [][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
		nmpAllNodes, nmpSurplus = options[0], options[1]
		info := &SearchInfo{}
		for _, beta := range []int{-MATE_IN_MAX, MATE_IN_MAX} {
			if allow, want := info.allowNullMove(beta-1, beta), options == [2]int{}; allow != want {
				t.Errorf("options=%v beta=%d allow=%t, want %t", options, beta, allow, want)
			}
		}
	}
}

func TestMultiCutRequiresLegalAlternative(t *testing.T) {
	originalSearchOptions(t)
	old := multiCut
	multiCut = 1
	t.Cleanup(func() { multiCut = old })

	t.Run("only TT move is legal", func(t *testing.T) {
		pos, info := newProbcutContractStateForFEN(t, "8/8/8/8/8/7r/2k5/K7 w - - 0 1", 3)
		info.ExcludedMove = adapterLegalMove(t, pos, "a1a2")
		info.ExcludedPly = 1
		info.evaluator.staticOracle = func(*Position) int { return 900 }
		before := snapshotPVPosition(pos)
		score := alphaBetaPV(pos, 3, 1, -41, -40, false, true, true, info)
		if score != -41 || info.RFPPrunes != 0 || info.NullMoveTries != 0 {
			t.Fatalf("excluded root score=%d reverse futility=%d null tries=%d",
				score, info.RFPPrunes, info.NullMoveTries)
		}
		assertPVPositionRestored(t, pos, before)
	})

	const depth, ttScore = 8, 120
	withAlternatives := func(t *testing.T) (*Position, *SearchInfo, uint64) {
		t.Helper()
		pos, info := newProbcutContractStateForFEN(t, "7k/8/8/8/8/8/8/KR6 w - - 0 1", depth)
		ttMove := adapterLegalMove(t, pos, "b1b2")
		info.evaluator.staticOracle = func(*Position) int { return -300 }
		info.tt.Set(pos.Hash(), ttMove, scoreToTT(ttScore, 2), 5, LowerBound, false)
		var ttChild uint64
		for _, move := range GenerateLegalMoves(pos) {
			ep, tag, hc, _ := pos.MakeMove(move)
			if move == ttMove {
				ttChild = pos.Hash()
			} else {
				info.tt.Set(pos.Hash(), EmptyMove, scoreToTT(-300, 3), depth, Exact, false)
			}
			pos.UnMakeMove(move, tag, ep, hc)
		}
		return pos, info, ttChild
	}

	t.Run("alternative proves cutoff", func(t *testing.T) {
		pos, info, _ := withAlternatives(t)
		before := snapshotPVPosition(pos)
		score := alphaBetaPV(pos, depth, 2, 99, 100, false, false, true, info)
		want := ttScore - SINGULAR_MARGIN*depth/tuneSingularMarginDivisor
		if score != want || info.SingularTries != 1 || info.ExcludedMove != EmptyMove {
			t.Fatalf("score=%d want=%d singular tries=%d excluded=%s",
				score, want, info.SingularTries, info.ExcludedMove.ToString())
		}
		assertPVPositionRestored(t, pos, before)
	})

	t.Run("TT reduction applies at PV nodes", func(t *testing.T) {
		oldReduction := multiCutTTReduction
		multiCutTTReduction = 2
		t.Cleanup(func() { multiCutTTReduction = oldReduction })
		pos, info, ttChild := withAlternatives(t)
		before := snapshotPVPosition(pos)
		// The TT eval reaches beta but singularBeta is below it, so the
		// alternative prevents an extension without proving a multi-cut.
		alphaBetaPV(pos, depth, 2, -1000, 115, true, false, false, info)
		_, _, childDepth, _, hit, _ := info.tt.Get(ttChild)
		if !hit || int(childDepth) != depth-1-multiCutTTReduction || info.SingularTries != 1 {
			t.Fatalf("TT child hit=%t depth=%d singular tries=%d", hit, childDepth, info.SingularTries)
		}
		assertPVPositionRestored(t, pos, before)
	})
}
