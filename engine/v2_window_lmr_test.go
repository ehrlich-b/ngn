package engine

import (
	"slices"
	"strings"
	"testing"
)

func TestV2WindowLMRUCI(t *testing.T) {
	want := []string{
		"option name V2_PostGapLMR type spin default 512 min 0 max 2048",
		"option name V2_PostGapMinM type spin default 3 min 2 max 8",
		"option name V2_WinDistLMR type spin default 512 min 0 max 2048",
		"option name V2_NoisySEELmr type spin default 1 min 0 max 1",
		"option name V2_ReDepthSplit type spin default 0 min 0 max 1",
	}
	for _, mode := range []string{"", "0", "true", "1"} {
		t.Setenv("NGN_TUNABLES", mode)
		uci := runUCI(t, "uci\nquit\n")
		for _, line := range want {
			name := strings.Split(line, " type ")[0] + " "
			if strings.Contains(uci, name) != (mode == "1") || (mode == "1" && !strings.Contains(uci, line+"\n")) {
				t.Errorf("NGN_TUNABLES=%q: unexpected advertisement for %s", mode, line)
			}
		}
		if strings.Contains(uci, "option name V2_TTMoveThreatHist ") {
			t.Errorf("NGN_TUNABLES=%q: advertised an option for existing behavior", mode)
		}
	}
	t.Logf("Only NGN_TUNABLES=1 advertises the five spins: %v", want)
}

func TestV2PostGapLMR(t *testing.T) {
	setSearchOptionForTest(t, &v2PostGapLMR, 0)
	setSearchOptionForTest(t, &v2WinDistLMR, 0)
	for _, tc := range []struct {
		name                  string
		moveCount, best, want int
		pv                    bool
	}{
		{"third move", 3, -256, 1024, false},
		{"cap", 3, -1024, 2048, false},
		{"second move", 2, -256, 0, false},
		{"PV", 3, -256, 0, true},
		{"mate", 3, -MATE_IN_MAX, 0, false},
		{"at alpha", 3, 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			control := v2LMRWindowReduction(tc.moveCount, 0, tc.best, -256, tc.pv, false)
			setSearchOptionForTest(t, &v2PostGapLMR, 512)
			got := v2LMRWindowReduction(tc.moveCount, 0, tc.best, -256, tc.pv, false)
			t.Logf("disabled=%d, enabled=%d", control, got)
			if control != 0 || got != tc.want {
				t.Fatalf("want disabled=0, enabled=%d", tc.want)
			}
		})
	}
	t.Run("configurable minimum", func(t *testing.T) {
		setSearchOptionForTest(t, &v2PostGapLMR, 512)
		setSearchOptionForTest(t, &v2PostGapMinM, 4)
		if third, fourth := v2LMRWindowReduction(3, 0, -256, 0, false, false), v2LMRWindowReduction(4, 0, -256, 0, false, false); third != 0 || fourth != 1024 {
			t.Fatalf("minimum 4: third=%d, fourth=%d", third, fourth)
		}
	})
}

func TestV2WinDistLMR(t *testing.T) {
	setSearchOptionForTest(t, &v2WinDistLMR, 0)
	setSearchOptionForTest(t, &v2PostGapLMR, 0)
	for _, tc := range []struct {
		name        string
		eval, want  int
		pv, inCheck bool
	}{
		{"below alpha", -256, 1024, false, false},
		{"cap", -1024, 2048, false, false},
		{"PV", -256, 0, true, false},
		{"in check", -256, 0, false, true},
		{"mate", -MATE_IN_MAX, 0, false, false},
		{"at alpha", 0, 0, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			control := v2LMRWindowReduction(2, 0, -256, tc.eval, tc.pv, tc.inCheck)
			setSearchOptionForTest(t, &v2WinDistLMR, 512)
			got := v2LMRWindowReduction(2, 0, -256, tc.eval, tc.pv, tc.inCheck)
			t.Logf("disabled=%d, enabled=%d", control, got)
			if control != 0 || got != tc.want {
				t.Fatalf("want disabled=0, enabled=%d", tc.want)
			}
		})
	}
	t.Run("static eval with shallow TT hit", func(t *testing.T) {
		const depth, ply, alpha, staticEval, ttScore = 4, 1, 0, -256, 0
		firstReduction := func(option int) int {
			setSearchOptionForTest(t, &v2WinDistLMR, option)
			pos, info, s := v2LMRTestState(t, depth)
			stm := pos.Turn()
			info.evaluator.staticOracle = func(p *Position) int {
				if p.Turn() == stm {
					return staticEval
				}
				return -staticEval
			}
			move := adapterLegalMove(t, pos, "h2h3")
			// The exact score can replace the pruning eval, but its depth prevents a TT cutoff.
			info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), move, scoreToTT(ttScore, ply), 1, Exact, false)
			found, reduction := false, 0
			s.lmrProbeObserver = func(currentPly, _, _, _, r int) {
				if currentPly == ply && !found {
					found, reduction = true, r
				}
			}
			s.search(pos, info, depth, ply, alpha, alpha+1, false)
			if !found || s.fr(ply).staticEval != staticEval {
				t.Fatalf("option %d: LMR probe=%v, static eval=%d, want probe with eval=%d", option, found, s.fr(ply).staticEval, staticEval)
			}
			return reduction
		}
		control, enabled := firstReduction(0), firstReduction(512)
		t.Logf("static eval=%d, TT score=%d, disabled reduction=%d, enabled reduction=%d", staticEval, ttScore, control, enabled)
		if delta := enabled - control; delta != 1024 {
			t.Fatalf("window-distance reduction delta=%d, want 1024", delta)
		}
	})
}

func TestV2NoisySEELmr(t *testing.T) {
	setSearchOptionForTest(t, &v2NoisySEELmr, 0)
	const depth, history = 5, 80
	pos := n3cPosition(t, "r3k3/p7/8/8/8/8/8/R3K3 w - - 0 1")
	move := adapterLegalMove(t, pos, "a1a7")
	see := staticExchangeEvaluation(pos, move)
	if seeNonLosingByMVV(move) {
		t.Fatal("fixture capture bypasses SEE pruning")
	}
	for _, tc := range []struct {
		name             string
		table, wantDepth int
	}{
		{"positive pruning depth", 1024, 3},
		{"pruning depth clamped to one", 5120, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			control := v2NoisySEEThreshold(depth, tc.table, 0, history)
			setSearchOptionForTest(t, &v2NoisySEELmr, 1)
			got := v2NoisySEEThreshold(depth, tc.table, 0, history)
			t.Logf("SEE=%d, disabled threshold=%d, enabled threshold=%d", see, control, got)
			if control != -87*depth-2 || got != -87*tc.wantDepth-2 || see < control || see >= got {
				t.Fatal("capture should survive raw-depth pruning and fail reduced-depth pruning")
			}
		})
	}
}

func TestV2ReDepthSplit(t *testing.T) {
	const newDepth, bestScore = 5, -20
	for _, tc := range []struct {
		name       string
		score, adj int
	}{
		{"deeper", 50, 1},
		{"shallower", -18, -1},
		{"same depth", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			controlZW, controlFull := v2LMRResearchDepths(newDepth, tc.score, bestScore)
			setSearchOptionForTest(t, &v2ReDepthSplit, 1)
			zw, full := v2LMRResearchDepths(newDepth, tc.score, bestScore)
			wantZW := newDepth + tc.adj
			t.Logf("default zero-window/full=%d/%d, enabled=%d/%d", controlZW, controlFull, zw, full)
			if controlZW != wantZW || controlFull != wantZW || zw != wantZW || full != newDepth {
				t.Fatalf("want default=%d/%d, enabled=%d/%d", wantZW, wantZW, wantZW, newDepth)
			}
		})
	}
}

func TestV2ReDepthSplitSearch(t *testing.T) {
	const depth, newDepth, beta = 5, 4, 100
	setSearchOptionForTest(t, &v2ReDepthSplit, 1)
	setSearchOptionForTest(t, &v2AlphaRaise, 0)
	setSearchOptionForTest(t, &v2IIRDepth, depth+1)
	setSearchOptionForTest(t, &v2LRQuietBase, 4096)
	setSearchOptionForTest(t, &v2LRQuietMul, 0)

	for _, tc := range []struct {
		name   string
		score  int
		wantZW int
	}{
		{"deeper", 80, newDepth + 1},
		{"shallower", 1, newDepth - 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The first move scores zero with the test evaluator. The first
			// reduced quiet gets a controlled score from a child TT entry.
			pos, info := newProbcutContractStateForFEN(t, "4k3/7p/8/8/8/8/P7/4K3 w - - 0 1", depth)
			s := info.history.v2state()
			s.prepare(info)
			var previous v2ContTable
			s.fr(0).cont = &previous

			var history *int16
			probeDepth := 0
			s.lmrProbeObserver = func(ply, _, full, reduced, _ int) {
				if ply != 0 || history != nil {
					return
				}
				move := s.fr(1).move
				if !v2Quiet(move) || full != newDepth || reduced >= newDepth-1 {
					t.Fatalf("fixture move %s: full depth=%d, reduced depth=%d", move.ToString(), full, reduced)
				}
				history = &previous[move.MovingPiece()][move.Destination()]
				probeDepth = reduced
				info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), EmptyMove, scoreToTT(-tc.score, 1), depth, Exact, false)
			}

			type searchCall struct{ depth, alpha, beta int }
			var calls []searchCall
			historyAtPV := 0
			s.searchObserver = func(ply, depth, alpha, beta int) {
				if ply != 1 || history == nil || len(calls) >= 3 {
					return
				}
				calls = append(calls, searchCall{depth, alpha, beta})
				if beta-alpha > 1 {
					historyAtPV = int(*history)
				}
			}
			s.search(pos, info, depth, 0, -1, beta, false)

			want := []searchCall{{probeDepth, -1, 0}, {tc.wantZW, -1, 0}, {newDepth, -beta, 0}}
			wantHistory := v2HistBonus(newDepth)
			t.Logf("child searches (depth, alpha, beta): %v, continuation history at PV entry: %d", calls, historyAtPV)
			if info.Stopped || !slices.Equal(calls, want) || historyAtPV != wantHistory {
				t.Fatalf("search calls=%v, want %v; continuation history=%d, want %d; stopped=%t",
					calls, want, historyAtPV, wantHistory, info.Stopped)
			}
		})
	}
}
