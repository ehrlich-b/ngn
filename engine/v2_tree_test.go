package engine

import "testing"

func TestV2NMPAllNodes(t *testing.T) {
	setSearchOptionForTest(t, &v2RFPDepth, 0)
	const depth, ply, eval, beta = 5, 1, 100, 0
	for _, tc := range []struct {
		name    string
		alpha   int
		cutNode bool
		want    [2]int
	}{
		{"all node", beta - 1, false, [2]int{0, 1}},
		{"cut node", beta - 1, true, [2]int{1, 1}},
		{"PV node", beta - 2, false, [2]int{0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for option, want := range tc.want {
				setSearchOptionForTest(t, &v2NMPAllNodes, option)
				pos, info, s := v2LMRTestState(t, depth)
				rootHash := pos.Hash()
				info.evaluator.staticOracle = func(p *Position) int {
					if p.Hash() == rootHash {
						return eval
					}
					return 0
				}
				probes := 0
				s.searchObserver = func(at, d, alpha, b int) {
					if at == ply+1 && s.fr(at).isNull {
						probes++
						r := v2NMPBase + depth/v2NMPDiv + min((eval-beta)/v2NMPEvalDiv, v2NMPEvalCap)
						if d != depth-r || alpha != -beta || b != -beta+1 {
							t.Fatalf("null search at depth %d and window [%d,%d]", d, alpha, b)
						}
					}
				}
				s.search(pos, info, depth, ply, tc.alpha, beta, tc.cutNode)
				t.Logf("V2_NMPAllNodes=%d: %d null probes", option, probes)
				if probes != want {
					t.Fatalf("got %d null probes, want %d", probes, want)
				}
			}
		})
	}
}

func TestV2RFPQuietTT(t *testing.T) {
	const depth, ply, eval, beta = 2, 1, 200, 10
	for option, wantLoop := range []bool{true, false} {
		setSearchOptionForTest(t, &v2RFPQuietTT, option)
		pos, info, s := v2LMRTestState(t, depth)
		rootHash := pos.Hash()
		info.evaluator.staticOracle = func(p *Position) int {
			if p.Hash() == rootHash {
				return eval
			}
			return 0
		}
		move := adapterLegalMove(t, pos, "h2h3")
		info.tt.Set(s.key(rootHash, pos.HalfMoveClock), move, 0, 0, LowerBound, false)
		reachedLoop := false
		s.moveLoopObserver = func(at int) {
			reachedLoop = reachedLoop || at == ply
		}
		score := s.search(pos, info, depth, ply, beta-1, beta, false)
		t.Logf("V2_RFPQuietTT=%d: entered move loop=%t, score=%d", option, reachedLoop, score)
		if reachedLoop != wantLoop || !wantLoop && score != (eval+beta)/2 {
			t.Fatalf("unexpected decision with option %d", option)
		}
	}
}

func TestV2GoodNoisyFP(t *testing.T) {
	const fen = "7k/8/8/8/n6p/8/8/R3K2R w - - 0 1"
	const depth, ply, alpha = 3, 1, 600
	for option, wantNonCheck := range []bool{true, false} {
		setSearchOptionForTest(t, &v2GoodNoisyFP, option)
		pos, info := newProbcutContractStateForFEN(t, fen, depth)
		s := info.history.v2state()
		s.prepare(info)
		tt := adapterLegalMove(t, pos, "e1d1")
		nonCheck := adapterLegalMove(t, pos, "a1a4")
		check := adapterLegalMove(t, pos, "h1h4")
		info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), tt, 0, 0, LowerBound, false)
		searched := make(map[Move]bool)
		s.searchObserver = func(at, _, _, _ int) {
			if at == ply+1 {
				searched[s.fr(at).move] = true
			}
		}
		s.search(pos, info, depth, ply, alpha, alpha+1, false)
		t.Logf("V2_GoodNoisyFP=%d: searched quiet TT=%t, non-checking capture=%t, checking capture=%t",
			option, searched[tt], searched[nonCheck], searched[check])
		if !searched[tt] || searched[nonCheck] != wantNonCheck || !searched[check] {
			t.Fatalf("unexpected capture selection with option %d", option)
		}
	}
}

func TestV2GoodCaptFP(t *testing.T) {
	const fen = "2n5/1P5k/8/8/n6p/8/8/R3K2R w - - 0 1"
	const depth, ply, alpha = 3, 1, 880
	for _, option := range []int{0, 200} {
		setSearchOptionForTest(t, &v2GoodCaptFP, option)
		pos, info := newProbcutContractStateForFEN(t, fen, depth)
		s := info.history.v2state()
		s.prepare(info)
		tt := adapterLegalMove(t, pos, "e1d1")
		capture := adapterLegalMove(t, pos, "a1a4")
		check := adapterLegalMove(t, pos, "h1h4")
		promotion := adapterLegalMove(t, pos, "b7c8q")
		info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), tt, 0, 0, LowerBound, false)
		searched := make(map[Move]bool)
		s.searchObserver = func(at, _, _, _ int) {
			if at == ply+1 {
				searched[s.fr(at).move] = true
			}
		}
		s.search(pos, info, depth, ply, alpha, alpha+1, false)
		t.Logf("V2_GoodCaptFP=%d: quiet TT=%t, capture=%t, checking capture=%t, capture promotion=%t",
			option, searched[tt], searched[capture], searched[check], searched[promotion])
		if !searched[tt] || searched[capture] != (option == 0) || !searched[check] || !searched[promotion] {
			t.Fatalf("unexpected capture selection with option %d", option)
		}
	}
}

func TestV2BadNoisyLMR(t *testing.T) {
	const fen = "r3k3/p7/8/8/7p/8/8/Q3K2R w - - 0 1"
	const depth, ply = 4, 1
	setSearchOptionForTest(t, &v2BNFPDepth, 0)
	setSearchOptionForTest(t, &v2SEENoisy, 300)
	setSearchOptionForTest(t, &v2LRQuietBase, 2048)
	setSearchOptionForTest(t, &v2LRQuietMul, 0)
	setSearchOptionForTest(t, &v2LRNoisyBase, 0)
	setSearchOptionForTest(t, &v2LRNoisyMul, 0)
	for option, wantDepth := range []int{3, 1} {
		setSearchOptionForTest(t, &v2BadNoisyLMR, option)
		pos, info := newProbcutContractStateForFEN(t, fen, depth)
		s := info.history.v2state()
		s.prepare(info)
		tt := adapterLegalMove(t, pos, "e1d1")
		bad := adapterLegalMove(t, pos, "a1a7")
		good := adapterLegalMove(t, pos, "h1h4")
		info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), tt, 0, 0, LowerBound, false)
		probes := make(map[Move]int)
		s.lmrProbeObserver = func(at, _, _, reduced, _ int) {
			if at == ply {
				probes[s.fr(at+1).move] = reduced
			}
		}
		s.search(pos, info, depth, ply, 1, 2, false)
		t.Logf("V2_BadNoisyLMR=%d: losing capture depth=%d, good capture depth=%d", option, probes[bad], probes[good])
		if probes[bad] != wantDepth || probes[good] != depth-1 {
			t.Fatalf("unexpected capture reductions with option %d", option)
		}
	}
}

func TestV2SafeCheckOnly(t *testing.T) {
	const fen = "7k/R7/6B1/8/8/8/5n2/K5R1 w - - 0 1"
	const depth, ply = 3, 1
	setSearchOptionForTest(t, &v2SEEQuiet, 200)
	setSearchOptionForTest(t, &v2LRQuietBase, 0)
	setSearchOptionForTest(t, &v2LRQuietMul, 0)
	for _, tc := range []struct {
		name  string
		alpha int
	}{
		{"futility", 650},
		{"LMP", 1},
		{"LMR", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "LMP" {
				setSearchOptionForTest(t, &v2LMPBase, 0)
				setSearchOptionForTest(t, &v2LMPQuad, 4)
			}
			for _, threat := range []struct {
				move string
				safe bool
			}{{"g1h1", false}, {"a7h7", true}} {
				var reduction [2]int
				for option := range reduction {
					setSearchOptionForTest(t, &v2SafeCheckOnly, option)
					pos, info := newProbcutContractStateForFEN(t, fen, depth)
					s := info.history.v2state()
					s.prepare(info)
					if tc.name == "LMP" {
						s.fr(ply - 2).staticEval = 0 // not improving: the LMP limit is one
					}
					move := adapterLegalMove(t, pos, threat.move)
					if !wave2GivesCheck(&pos.Board, move) || (staticExchangeEvaluation(pos, move) >= 0) != threat.safe {
						t.Fatalf("invalid check fixture %s", threat.move)
					}
					setSearchOptionForTest(t, &v2KillerBonus, 1<<20)
					setSearchOptionForTest(t, &v2CounterBonus, 1<<19)
					s.fr(ply).killerStore = move
					tt := adapterLegalMove(t, pos, "a1b1")
					info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), tt, 0, 0, LowerBound, false)
					searched := false
					s.lmrProbeObserver = func(at, _, _, _, r int) {
						if at == ply && s.fr(at+1).move == move {
							searched, reduction[option] = true, r
						}
					}
					s.search(pos, info, depth, ply, tc.alpha, tc.alpha+1, false)
					wantSearched := option == 0 || threat.safe || tc.name == "LMR"
					t.Logf("V2_SafeCheckOnly=%d: %s searched=%t reduction=%d", option, threat.move, searched, reduction[option])
					if searched != wantSearched {
						t.Fatalf("%s with option %d: searched=%t, want %t", threat.move, option, searched, wantSearched)
					}
				}
				if tc.name == "LMR" && reduction[1]-reduction[0] != v2LRCheck*b2i(!threat.safe) {
					t.Fatalf("%s: unexpected LMR delta %d", threat.move, reduction[1]-reduction[0])
				}
			}
		})
	}
}

func TestV2ThreatLMR(t *testing.T) {
	const fen = "7k/2p5/R7/2p5/3R4/8/8/K7 w - - 0 1"
	const depth, ply = 4, 1
	setSearchOptionForTest(t, &v2SEEQuiet, 200)
	setSearchOptionForTest(t, &v2LRQuietBase, 0)
	setSearchOptionForTest(t, &v2LRQuietMul, 0)
	for _, tc := range []struct {
		name, move string
		wantDelta  int
	}{
		{"into threat", "a6d6", 512},
		{"away from threat", "d4d3", -256},
		{"both squares threatened", "d4d6", 256},
		{"neither square threatened", "a6a5", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reduction [2]int
			for i, option := range []int{0, 512} {
				setSearchOptionForTest(t, &v2ThreatLMR, option)
				pos, info := newProbcutContractStateForFEN(t, fen, depth)
				s := info.history.v2state()
				s.prepare(info)
				move := adapterLegalMove(t, pos, tc.move)
				setSearchOptionForTest(t, &v2KillerBonus, 1<<20)
				setSearchOptionForTest(t, &v2CounterBonus, 1<<19)
				s.fr(ply).killerStore = move
				tt := adapterLegalMove(t, pos, "a1b1")
				info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), tt, 0, 0, LowerBound, false)
				found := false
				s.lmrProbeObserver = func(at, _, _, _, r int) {
					if at == ply && s.fr(at+1).move == move {
						found, reduction[i] = true, r
					}
				}
				s.search(pos, info, depth, ply, 1, 2, false)
				t.Logf("V2_ThreatLMR=%d: %s reduction=%d", option, tc.move, reduction[i])
				if !found {
					t.Fatalf("no LMR probe for %s with option %d", tc.move, option)
				}
			}
			if delta := reduction[1] - reduction[0]; delta != tc.wantDelta {
				t.Fatalf("reduction delta=%d, want %d", delta, tc.wantDelta)
			}
		})
	}
}

type v2TreeLMRProbe struct {
	newDepth  int
	depth     int
	reduction int
}

func (off v2TreeLMRProbe) checkDelta(t *testing.T, on v2TreeLMRProbe, delta int) {
	t.Helper()
	if got := on.reduction - off.reduction; got != delta {
		t.Fatalf("spin off: %+v, spin on: %+v, reduction delta %d, want %d", off, on, got, delta)
	}
	// A fractional increase can cross one ply boundary, or leave the depth unchanged.
	maxDepthDrop := (off.reduction+delta)/1024 - off.reduction/1024
	if drop := off.depth - on.depth; off.newDepth != on.newDepth || drop < 0 || drop > maxDepthDrop {
		t.Fatalf("spin off: %+v, spin on: %+v, unexpected probe depth change", off, on)
	}
}

func TestV2ThreatLMRInto(t *testing.T) {
	const fen = "7k/2p5/R7/2p5/3R4/8/8/K7 w - - 0 1"
	const depth, ply = 4, 1
	setSearchOptionForTest(t, &v2SEEQuiet, 200)
	setSearchOptionForTest(t, &v2LRQuietBase, 768)
	setSearchOptionForTest(t, &v2LRQuietMul, 0)
	for _, tc := range []struct {
		move string
		into bool
	}{
		{"a6d6", true},  // into threat
		{"d4d3", false}, // away from threat
		{"d4d6", true},  // both threatened
		{"a6a5", false}, // neither threatened
	} {
		t.Run(tc.move, func(t *testing.T) {
			const enabled = 512
			var probes [2]v2TreeLMRProbe
			for i, option := range []int{0, enabled} {
				setSearchOptionForTest(t, &v2ThreatLMRInto, option)
				pos, info := newProbcutContractStateForFEN(t, fen, depth)
				s := info.history.v2state()
				s.prepare(info)
				move := adapterLegalMove(t, pos, tc.move)
				setSearchOptionForTest(t, &v2KillerBonus, 1<<20)
				setSearchOptionForTest(t, &v2CounterBonus, 1<<19)
				s.fr(ply).killerStore = move
				tt := adapterLegalMove(t, pos, "a1b1")
				info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), tt, 0, 0, LowerBound, false)
				found := false
				s.lmrProbeObserver = func(at, _, newDepth, reduced, r int) {
					if at == ply && s.fr(at+1).move == move {
						found = true
						probes[i] = v2TreeLMRProbe{newDepth, reduced, r}
					}
				}
				s.search(pos, info, depth, ply, 1, 2, false)
				if !found {
					t.Fatalf("no LMR probe for %s with V2_ThreatLMRInto=%d", tc.move, option)
				}
				t.Logf("V2_ThreatLMRInto=%d: %+v", option, probes[i])
			}
			probes[0].checkDelta(t, probes[1], enabled*b2i(tc.into))
		})
	}
}

func TestV2QCheckEvasionPrune(t *testing.T) {
	const fen = "4r2k/8/8/8/3p4/8/3B4/4K3 w - - 0 1"
	const ply = 1
	for _, tc := range []struct {
		name, ttMove string
		keepLosing   bool
	}{
		{"after a safe evasion", "e1d1", false},
		{"losing evasion is the TT move", "d2e3", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, option := range []int{0, 1} {
				setSearchOptionForTest(t, &v2QCheckEvasionPrune, option)
				pos, info := newProbcutContractStateForFEN(t, fen, 1)
				s := info.history.v2state()
				s.prepare(info)
				safe := adapterLegalMove(t, pos, "e1d1")
				losing := adapterLegalMove(t, pos, "d2e3")
				if !pos.IsInCheck() || !v2Quiet(losing) || staticExchangeEvaluation(pos, losing) >= 0 {
					t.Fatal("fixture must start in check and have a losing quiet evasion")
				}
				tt := adapterLegalMove(t, pos, tc.ttMove)
				info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), tt, 0, 0, UpperBound, false)
				safeHash := probcutChild(t, pos, safe).Hash()
				losingHash := probcutChild(t, pos, losing).Hash()
				searched := make(map[uint64]bool)
				info.evaluator.transitionObserver = func(child *Position, evaluator *workerEvaluator) {
					if evaluator.evaluationDepth() == 1 {
						searched[child.Hash()] = true
					}
				}
				score := s.qsearch(pos, info, ply, -1000, 1000)
				t.Logf("V2_QCheckEvasionPrune=%d: safe=%t, losing=%t, score=%d",
					option, searched[safeHash], searched[losingHash], score)
				if !searched[safeHash] || searched[losingHash] != (option == 0 || tc.keepLosing) || score <= -MATE_IN_MAX {
					t.Fatal("unexpected check-evasion decision")
				}
			}
		})
	}
}

func TestV2LMRUpperTT(t *testing.T) {
	const fen = "7k/8/8/8/n6p/8/8/R3K2R w - - 0 1"
	const depth, ply, alpha = 4, 1, 1
	setSearchOptionForTest(t, &v2LRQuietBase, 768)
	setSearchOptionForTest(t, &v2LRQuietMul, 0)
	setSearchOptionForTest(t, &v2LRNoisyBase, 768)
	setSearchOptionForTest(t, &v2LRNoisyMul, 0)
	setSearchOptionForTest(t, &v2LRCutoffs, 0)
	for _, tc := range []struct {
		name    string
		bound   NodeType
		score   int
		beta    int
		applies bool
	}{
		{"upper at alpha", UpperBound, alpha, alpha + 1, true},
		{"upper below alpha", UpperBound, alpha - 1, alpha + 1, true},
		{"upper above alpha", UpperBound, alpha + 1, alpha + 1, false},
		{"lower bound", LowerBound, alpha, alpha + 1, false},
		{"PV node", UpperBound, alpha, alpha + 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const enabled = 512
			var quietProbes, captureProbes [2]v2TreeLMRProbe
			for i, option := range []int{0, enabled} {
				setSearchOptionForTest(t, &v2LMRUpperTT, option)
				pos, info := newProbcutContractStateForFEN(t, fen, depth)
				s := info.history.v2state()
				s.prepare(info)
				tt := adapterLegalMove(t, pos, "e1d1")
				quiet := adapterLegalMove(t, pos, "h1g1")
				capture := adapterLegalMove(t, pos, "a1a4")
				info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), tt, scoreToTT(tc.score, ply), 0, tc.bound, false)
				seen := make(map[Move]v2TreeLMRProbe)
				s.lmrProbeObserver = func(at, _, newDepth, reduced, r int) {
					if at == ply {
						seen[s.fr(at+1).move] = v2TreeLMRProbe{newDepth, reduced, r}
					}
				}
				s.search(pos, info, depth, ply, alpha, tc.beta, false)
				quietProbe, sawQuiet := seen[quiet]
				captureProbe, sawCapture := seen[capture]
				if !sawQuiet || !sawCapture {
					t.Fatalf("V2_LMRUpperTT=%d: quiet probe seen=%t, capture probe seen=%t", option, sawQuiet, sawCapture)
				}
				quietProbes[i], captureProbes[i] = quietProbe, captureProbe
				t.Logf("V2_LMRUpperTT=%d: quiet=%+v, capture=%+v", option, quietProbe, captureProbe)
			}
			delta := enabled * b2i(tc.applies)
			quietProbes[0].checkDelta(t, quietProbes[1], delta)
			captureProbes[0].checkDelta(t, captureProbes[1], delta)
		})
	}
}
