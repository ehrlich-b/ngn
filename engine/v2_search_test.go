package engine

import "testing"

// useV1Search runs one test against the v1 searcher (SearchV2=0). Since 0.5.0, v2 is the default; tests that inspect
// v1's own tables, traces or depth behavior pin v1 with this, so the v1 fallback stays covered.
func useV1Search(t *testing.T) {
	t.Helper()
	old := SearchV2
	SearchV2 = 0
	t.Cleanup(func() { SearchV2 = old })
}

func TestV2IsTheDefaultSearch(t *testing.T) {
	if SearchV2 != 1 {
		t.Fatalf("SearchV2 = %d, want 1 (v2 is the default since 0.5.0)", SearchV2)
	}
}

func TestV2FindsShortMates(t *testing.T) {
	for _, tc := range []struct {
		fen   string
		depth int
		move  string
	}{
		{"r1bqkb1r/pppp1ppp/2n2n2/4p2Q/2B1P3/8/PPPP1PPP/RNB1K1NR w KQkq - 4 4", 4, "h5f7"}, // mate in 1
		{"6k1/5ppp/8/8/8/8/5PPP/R5K1 w - - 0 1", 4, "a1a8"},                                // back-rank mate in 1
	} {
		pos, err := ParseFEN(tc.fen)
		if err != nil {
			t.Fatal(err)
		}
		ClearStop()
		defaultSearchEngine, _ = NewSearchEngineWithHash(DEFAULT_CACHE_SIZE)
		info := SearchIterativeDeepening(pos, tc.depth, nil)
		if info.BestMove.ToString() != tc.move || info.BestScore < MATE_IN_MAX {
			t.Fatalf("%s: move=%s score=%d, want %s with a mate score", tc.fen, info.BestMove.ToString(), info.BestScore, tc.move)
		}
	}
}

func TestV2RFPTtPvMargin(t *testing.T) {
	const depth, ply, beta = 2, 1, 100
	const inCheckFEN = "r3k3/pp6/8/8/8/8/4r1PP/4K2R w - - 0 1"
	margin := v2RFPMul*depth - v2RFPImprove
	for _, tc := range []struct {
		name, fen      string
		alpha, surplus int
		ttPv           bool
		wantCutoff     [2]bool
	}{
		{"TT-PV", v2LMRTestFEN, beta - 1, 500, true, [2]bool{false, true}},
		{"TT-PV below margin", v2LMRTestFEN, beta - 1, margin + 79, true, [2]bool{false, false}},
		{"TT-PV at margin", v2LMRTestFEN, beta - 1, margin + 80, true, [2]bool{false, true}},
		{"ordinary non-PV", v2LMRTestFEN, beta - 1, margin, false, [2]bool{true, true}},
		{"PV", v2LMRTestFEN, beta - 2, 500, true, [2]bool{false, false}},
		{"in check", inCheckFEN, beta - 1, 500, true, [2]bool{false, false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i, option := range []int{0, 80} {
				setSearchOptionForTest(t, &v2RFPTtPvMargin, option)
				pos, info := newProbcutContractStateForFEN(t, tc.fen, depth)
				s := info.history.v2state()
				s.prepare(info)
				info.evaluator.staticOracle = func(*Position) int { return beta + tc.surplus }
				if tc.ttPv {
					key := s.key(pos.Hash(), pos.HalfMoveClock)
					info.tt.Set(key, EmptyMove, scoreToTT(beta+tc.surplus, ply), 0, UpperBound, true)
				}
				enteredMoveLoop := false
				s.moveLoopObserver = func(currentPly int) {
					enteredMoveLoop = enteredMoveLoop || currentPly == ply
				}
				score := s.search(pos, info, depth, ply, tc.alpha, beta, false)
				cutoff := !enteredMoveLoop
				t.Logf("V2_RFPTtPvMargin=%d: score=%d, RFP cutoff=%t", option, score, cutoff)
				if info.Stopped || cutoff != tc.wantCutoff[i] || (cutoff && score != beta+tc.surplus/2) {
					t.Fatalf("stopped=%t, cutoff=%t, want cutoff=%t at option %d", info.Stopped, cutoff, tc.wantCutoff[i], option)
				}
			}
		})
	}
}

const v2QuietPruningFEN = "7k/8/8/4p3/8/8/3P4/KN6 w - - 0 1"

type v2QuietPruningCase struct {
	fen, move               string
	depth, ply, alpha, hist int
	cutNode, ttTarget       bool
}

func (tc v2QuietPruningCase) searched(t *testing.T) bool {
	t.Helper()
	setSearchOptionForTest(t, &v2KillerBonus, 1<<20)
	setSearchOptionForTest(t, &v2CounterBonus, 1<<19)
	pos, info := newProbcutContractStateForFEN(t, tc.fen, tc.depth)
	s := info.history.v2state()
	s.prepare(info)
	target := adapterLegalMove(t, pos, tc.move)
	first := adapterLegalMove(t, pos, "b1a3")
	if tc.ttTarget {
		first = target
	}
	firstHash := probcutChild(t, pos, first).Hash()
	targetHash := probcutChild(t, pos, target).Hash()

	// Search the hash move first and score it at zero to reach the target
	// without an alpha raise or a cutoff. Order the target as the first killer.
	info.tt.Set(pos.Hash(), first, 0, int8(max(0, tc.depth-4)), UpperBound, false)
	info.tt.Set(firstHash, EmptyMove, 0, int8(tc.depth), Exact, false)
	s.fr(tc.ply).killerStore = target
	p := &s.pickers[0]
	s.ensureThreats(p, pos)
	*s.mainEntry(p, pos.Turn(), target) = int16(tc.hist)
	if tc.cutNode {
		s.fr(tc.ply - 2).staticEval = 0 // equal static evaluations are non-improving
	}

	var sawFirst, sawTarget bool
	info.evaluator.transitionObserver = func(child *Position, evaluator *workerEvaluator) {
		if evaluator.evaluationDepth() == 1 {
			sawFirst = sawFirst || child.Hash() == firstHash
			sawTarget = sawTarget || child.Hash() == targetHash
		}
	}
	s.search(pos, info, tc.depth, tc.ply, tc.alpha, tc.alpha+1, tc.cutNode)
	if info.Stopped || !sawFirst {
		t.Fatalf("stopped=%t first move searched=%t", info.Stopped, sawFirst)
	}
	return sawTarget
}

func TestV2LmrDepthHistoryPruning(t *testing.T) {
	const divisor = 8192
	// Keep the SEE clamp case isolated from the separate history cutoff.
	setSearchOptionForTest(t, &v2HistPruneD, 0)
	// At move two the base pruning depth is 1 at depth 3 and 2 at depth 4.
	// d2d3 is safe, while d2d4 loses a pawn to e5xd4.
	for _, tc := range []struct {
		name, move         string
		depth, alpha, hist int
		wantOff, wantOn    bool
	}{
		{"futility/positive", "d2d3", 3, 270, divisor, false, true},
		{"futility/negative", "d2d3", 3, 135, -divisor, true, false},
		{"see/positive", "d2d4", 3, 0, divisor, false, true},
		{"see/negative", "d2d4", 4, 0, -divisor, true, false},
		{"see/clamp", "d2d4", 3, 0, -3 * divisor, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, option := range []struct {
				name  string
				value int
				want  bool
			}{
				{"off", 0, tc.wantOff},
				{"on", divisor, tc.wantOn},
			} {
				t.Run(option.name, func(t *testing.T) {
					setSearchOptionForTest(t, &v2LmrDepthHist, option.value)
					probe := v2QuietPruningCase{fen: v2QuietPruningFEN, move: tc.move, depth: tc.depth, ply: 1, alpha: tc.alpha, hist: tc.hist}
					wantDepth := max(0, tc.depth-2)
					if option.value != 0 {
						wantDepth = max(0, wantDepth+tc.hist/divisor)
					}
					if got := v2QuietPruningDepth(tc.depth, 1024, 0, tc.hist); got != wantDepth {
						t.Fatalf("pruning depth=%d, want %d for history %d", got, wantDepth, tc.hist)
					}
					if searched := probe.searched(t); searched != option.want {
						t.Fatalf("%s searched=%t, want %t for history %d", tc.move, searched, option.want, tc.hist)
					}
				})
			}
		})
	}
}

func TestV2HistPruneLMR(t *testing.T) {
	setSearchOptionForTest(t, &v2LRQuietBase, 3072)
	setSearchOptionForTest(t, &v2LmrDepthHist, 0)
	setSearchOptionForTest(t, &v2FullLMRDepth, 0)
	// Isolate the history cutoff from quiet futility in this fixture.
	setSearchOptionForTest(t, &v2FutHistDiv, 1024)
	v2EnsureLMR()
	if d := v2QuietPruningDepth(6, int(v2LMR[0][6][2]), 0, -20000); d != 2 {
		t.Fatalf("pruning depth=%d, want 2", d)
	}
	const checkingFEN = "8/8/8/4p3/4k3/7R/3P4/KN6 w - - 0 1"
	for _, tc := range []struct {
		name            string
		probe           v2QuietPruningCase
		wantOff, wantOn bool
	}{
		{"late quiet", v2QuietPruningCase{fen: v2QuietPruningFEN, move: "d2d3", depth: 6, ply: 1, hist: -20000}, true, false},
		{"below adjusted threshold", v2QuietPruningCase{fen: v2QuietPruningFEN, move: "d2d3", depth: 6, ply: 1, hist: -8000}, true, false},
		{"above adjusted threshold", v2QuietPruningCase{fen: v2QuietPruningFEN, move: "d2d3", depth: 6, ply: 1, hist: -7000}, true, true},
		{"zero depth with mild history", v2QuietPruningCase{fen: v2QuietPruningFEN, move: "d2d3", depth: 2, ply: 1, hist: -1}, true, true},
		{"zero depth below one-ply threshold", v2QuietPruningCase{fen: v2QuietPruningFEN, move: "d2d3", depth: 2, ply: 1, hist: -4000}, true, false},
		{"root", v2QuietPruningCase{fen: v2QuietPruningFEN, move: "d2d3", depth: 6, hist: -20000}, true, true},
		{"hash move", v2QuietPruningCase{fen: v2QuietPruningFEN, move: "d2d3", depth: 6, ply: 1, hist: -20000, ttTarget: true}, true, true},
		{"checking quiet", v2QuietPruningCase{fen: checkingFEN, move: "d2d3", depth: 6, ply: 1, hist: -20000}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, option := range []struct {
				value int
				want  bool
			}{
				{0, tc.wantOff}, {1, tc.wantOn},
			} {
				setSearchOptionForTest(t, &v2HistPruneLMR, option.value)
				if searched := tc.probe.searched(t); searched != option.want {
					t.Fatalf("V2_HistPruneLMR=%d: searched=%t, want %t", option.value, searched, option.want)
				}
			}
		})
	}
}

func TestV2FullLMRDepth(t *testing.T) {
	probe := v2QuietPruningCase{fen: v2QuietPruningFEN, move: "d2d3", depth: 4, ply: 1, alpha: 150, cutNode: true}
	v2EnsureLMR()
	table := int(v2LMR[0][probe.depth][2])
	node := v2LMRNodeReduction(true, false, false, false)
	base := probe.depth - 1 - table/1024
	for _, option := range []int{0, 1} {
		setSearchOptionForTest(t, &v2FullLMRDepth, option)
		want := base
		if option != 0 {
			want = max(0, probe.depth-1-(table+node)/1024)
			if want >= base {
				t.Fatalf("fixture needs a reduction of at least one ply: base=%d, want=%d", base, want)
			}
		}
		if got := v2QuietPruningDepth(probe.depth, table, node, 0); got != want {
			t.Fatalf("V2_FullLMRDepth=%d: pruning depth=%d, want %d", option, got, want)
		}
		if got := v2QuietPruningDepth(1, table, node, 0); got != 0 {
			t.Fatalf("V2_FullLMRDepth=%d: shallow pruning depth=%d, want 0", option, got)
		}
		if searched := probe.searched(t); searched != (option == 0) {
			t.Fatalf("V2_FullLMRDepth=%d: late quiet searched=%t", option, searched)
		}
	}
}

func TestV2TTReplaceMiss(t *testing.T) {
	for _, option := range []int{0, 1} {
		setSearchOptionForTest(t, &v2TTReplaceMiss, option)
		tt := NewCache(1)
		stride := uint64(tt.mask + 1)
		for way := 0; way < ttWays; way++ {
			tt.Set(stride*uint64(way), EmptyMove, 0, int8(way+2), Exact, false)
		}
		incoming := stride * ttWays
		tt.setV2(incoming, EmptyMove, 0, 0, UpperBound, false)
		_, _, _, _, newHit, _ := tt.Get(incoming)
		_, _, _, _, weakestHit, _ := tt.Get(0)
		if newHit != (option == 1) || weakestHit != (option == 0) {
			t.Fatalf("V2_TTReplaceMiss=%d: incoming hit=%t, weakest hit=%t", option, newHit, weakestHit)
		}
		for way := 1; way < ttWays; way++ {
			if _, _, _, _, hit, _ := tt.Get(stride * uint64(way)); !hit {
				t.Fatalf("V2_TTReplaceMiss=%d: displaced stronger way %d", option, way)
			}
		}
	}
}

func TestV2QsTTPv(t *testing.T) {
	const ply = 1
	for _, option := range []int{0, 1} {
		setSearchOptionForTest(t, &v2QsTTPv, option)
		pos, info := newProbcutContractStateForFEN(t, v2QuietPruningFEN, 1)
		s := info.history.v2state()
		s.prepare(info)
		key := s.key(pos.Hash(), pos.HalfMoveClock)
		info.tt.Set(key, EmptyMove, 99, 1, UpperBound, true)
		s.qsearch(pos, info, ply, -100, 100)
		_, score, depth, _, hit, pv := info.tt.Get(key)
		if info.Stopped || !hit || score != 0 || depth != 0 || pv != (option == 1) {
			t.Fatalf("V2_QsTTPv=%d: stopped=%t hit=%t score=%d depth=%d pv=%t", option, info.Stopped, hit, score, depth, pv)
		}
	}
}

func TestV2CorrContPair(t *testing.T) {
	start := newUCIStartingPosition()
	older := adapterLegalMove(t, start, "g1f3")
	black := probcutChild(t, start, older)
	newer := adapterLegalMove(t, black, "g8f6")
	other := adapterLegalMove(t, black, "b8c6")
	pos := probcutChild(t, black, newer)
	keys := v2CorrKeysOf(&pos.Board)

	setSearchOptionForTest(t, &v2CorrContPair, 0)
	var off, on v2Corr
	for i := 0; i < 4; i++ {
		off.update(White, &keys, newer, older, 100, 6)
	}
	control := off.value(White, &keys, newer, older)
	otherControl := off.value(White, &keys, other, older)
	if off.contPair != nil {
		t.Fatal("disabled correction allocated a pair table")
	}

	setSearchOptionForTest(t, &v2CorrContPair, 256)
	on.update(White, &keys, newer, EmptyMove, 100, 6)
	if on.contPair != nil {
		t.Fatal("allocated a pair table with only one previous move")
	}
	on.clear()
	for i := 0; i < 4; i++ {
		on.update(White, &keys, newer, older, 100, 6)
	}
	if on.contPair == nil || on.value(White, &keys, newer, older) <= control {
		t.Fatal("enabled pair correction did not increase for the trained pair")
	}
	if got := on.value(White, &keys, other, older); got != otherControl {
		t.Fatalf("untrained pair correction=%d, want %d", got, otherControl)
	}
	on.clear()
	if got := on.value(White, &keys, newer, older); got != 0 {
		t.Fatalf("cleared pair correction=%d, want 0", got)
	}
}

func TestParseSearchParamsMateAndBareGo(t *testing.T) {
	if p := parseSearchParams([]string{"mate", "3"}); p.Depth != 6 || p.Infinite {
		t.Fatalf("go mate 3: depth=%d infinite=%v, want depth 6", p.Depth, p.Infinite)
	}
	if p := parseSearchParams([]string{"depth", "4", "mate", "3"}); p.Depth != 4 {
		t.Fatalf("go depth 4 mate 3: depth=%d, want the explicit 4", p.Depth)
	}
	if p := parseSearchParams(nil); !p.Infinite {
		t.Fatal("bare go: want infinite (search until stop)")
	}
	if p := parseSearchParams([]string{"wtime", "1000", "btime", "1000"}); p.Infinite {
		t.Fatal("clocked go must not be infinite")
	}
}
