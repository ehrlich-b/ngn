package engine

import "testing"

func TestV2FailLowTTPv(t *testing.T) {
	setSearchOptionForTest(t, &v2RFPDepth, 0)
	setSearchOptionForTest(t, &v2NMPBase, 0)
	for _, tc := range []struct {
		name          string
		option, depth int
		parent, want  bool
	}{
		{"off", 0, 4, true, false},
		{"on", 1, 4, true, true},
		{"shallow", 1, 3, true, false},
		{"non-pv parent", 1, 4, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setSearchOptionForTest(t, &v2FailLowTTPv, tc.option)
			pos, info, s := v2LMRTestState(t, tc.depth)
			s.fr(0).ttPv = tc.parent
			const alpha = 1000
			score := s.search(pos, info, tc.depth, 1, alpha, alpha+1, false)
			_, _, depth, bound, hit, pv := info.tt.Get(s.key(pos.Hash(), pos.HalfMoveClock))
			if info.Stopped || !hit || int(depth) != tc.depth || score > alpha || bound != UpperBound || pv != tc.want {
				t.Fatalf("score=%d depth=%d bound=%v hit=%t ttPv=%t, want fail-low store at depth %d with ttPv=%t",
					score, depth, bound, hit, pv, tc.depth, tc.want)
			}
			t.Logf("depth=%d score=%d stored ttPv=%t", depth, score, pv)
		})
	}
}

func TestV2TTPvLMRSplit(t *testing.T) {
	for _, tc := range []struct {
		name               string
		hit, deep, cut     bool
		off, before, after int
	}{
		{"no TT-PV hit", false, true, true, 0, 0, 0},
		{"score only", true, false, true, 0, 1024, 0},
		{"score and depth", true, true, false, v2LRTTPvGood, 2048, 1024},
		{"score and cut depth", true, true, true, v2LRTTPvGood, 3072, 2048},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const ttScore = 120
			for _, step := range []struct{ option, alpha, want int }{
				{0, ttScore - 1, tc.off},
				{0, ttScore, 0},
				{1, ttScore - 1, tc.before},
				{1, ttScore, tc.after},
			} {
				setSearchOptionForTest(t, &v2TTPvLMRSplit, step.option)
				got := v2LMRTTPvBonus(tc.hit, ttScore > step.alpha, tc.deep, tc.cut)
				if got != step.want {
					t.Fatalf("option=%d alpha=%d bonus=%d, want %d", step.option, step.alpha, got, step.want)
				}
				t.Logf("option=%d alpha=%d LMR bonus=%d", step.option, step.alpha, got)
			}
		})
	}
}

func TestV2TTPvLMRSplitSearch(t *testing.T) {
	setSearchOptionForTest(t, &v2AlphaRaise, 0)
	var reductions [2]int
	for option := range reductions {
		setSearchOptionForTest(t, &v2TTPvLMRSplit, option)
		pos, info, s := v2LMRTestState(t, 3)
		move := adapterLegalMove(t, pos, "h2h3")
		// The TT score beats alpha, but the entry is one ply too shallow.
		info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), move, 120, 2, LowerBound, true)
		found := false
		s.lmrProbeObserver = func(ply, _, _, _, reduction int) {
			if ply == 0 && !found {
				found = true
				reductions[option] = reduction
			}
		}
		s.search(pos, info, 3, 0, -1000, 1000, false)
		if !found || info.Stopped {
			t.Fatalf("option=%d: search failed to complete with an LMR probe", option)
		}
	}
	t.Logf("first LMR probe reduction: off=%d on=%d", reductions[0], reductions[1])
	if reductions[0]-reductions[1] != 1024 {
		t.Fatal("score-only TT-PV bonus must reduce the LMR reduction by 1024")
	}
}
