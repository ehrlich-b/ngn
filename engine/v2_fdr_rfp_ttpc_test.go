package engine

import "testing"

func TestV2C2FullDepthRed(t *testing.T) {
	setSearchOptionForTest(t, &v2RFPDepth, 0)
	setSearchOptionForTest(t, &v2LRCut, 4096)
	setSearchOptionForTest(t, &v2LRHistQuiet, 4096)
	setSearchOptionForTest(t, &v2LRNoTTCutRed, 1)
	for _, tc := range []struct {
		name                           string
		toggle, threshold, depth, want int
		ttMove, goodHistory            bool
	}{
		{"legacy depth floor", 0, 3072, 2, 1, false, false},
		{"qsearch", 1, 3072, 2, 0, false, false},
		{"disabled parent", 1, 0, 2, 1, false, false},
		{"legacy no TT move", 0, 8192, 3, 1, false, false},
		{"new rule takes precedence", 1, 8192, 3, 2, false, false},
		{"TT move discount", 1, 3072, 2, 1, true, false},
		{"neutral first history", 1, 1024, 2, 0, true, false},
		{"good first history", 1, 1024, 2, 1, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setSearchOptionForTest(t, &v2FDRv2, tc.toggle)
			setSearchOptionForTest(t, &v2FullDepthRed, tc.threshold)
			pos, info := newProbcutContractStateForFEN(t, v2LMRTestFEN, tc.depth)
			s := info.history.v2state()
			s.prepare(info)
			s.nmpMinPly = v2MaxPly
			if tc.ttMove {
				move := adapterLegalMove(t, pos, "h2h3")
				info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), move, 0, 1, UpperBound, false)
				if tc.goodHistory {
					p := &v2Picker{}
					s.ensureThreats(p, pos)
					*s.mainEntry(p, pos.Turn(), move) = v2HistLimit
				}
			}
			first := -1
			s.searchObserver = func(ply, depth, _, _ int) {
				if ply == 2 && first == -1 {
					first = depth
				}
			}
			s.search(pos, info, tc.depth, 1, 49, 50, true)
			if first != tc.want {
				t.Fatalf("first child depth=%d, want %d", first, tc.want)
			}
		})
	}
}

func TestV2C2FullDepthAdjustment(t *testing.T) {
	setSearchOptionForTest(t, &v2LRCutoffs, 900)
	for _, tc := range []struct {
		r, cutoffs, want   int
		noTTMove, isTTMove bool
	}{
		{400, 2, 2448, true, false},
		{400, 3, 3348, true, false},
		{400, 3, 0, false, true},
		{3000, 3, 1852, false, true},
		{400, 3, 1300, false, false},
	} {
		if got := v2FDRv2Adjust(tc.r, tc.cutoffs, tc.noTTMove, tc.isTTMove); got != tc.want {
			t.Fatalf("adjustment for %+v = %d", tc, got)
		}
	}
}

func TestV2C2ReverseFutility(t *testing.T) {
	setSearchOptionForTest(t, &v2RFPMul, 122)
	setSearchOptionForTest(t, &v2RFPImprove, 0)
	setSearchOptionForTest(t, &v2RFPWorsen, 0)
	setSearchOptionForTest(t, &v2ComplexRFP, 0)
	for _, tc := range []struct {
		name                     string
		scale, third, eval, want int
		cut, hit, prunes         bool
	}{
		{"unscaled below margin", 0, 0, 121, 0, true, false, false},
		{"unscaled at margin", 0, 0, 122, 61, true, false, true},
		{"scaled below margin", 1, 0, 84, 0, true, false, false},
		{"scaled at margin", 1, 0, 85, 42, true, false, true},
		{"TT hit without move keeps margin", 1, 0, 85, 0, true, true, false},
		{"non-cut node keeps margin", 1, 0, 85, 0, false, false, false},
		{"third with unscaled margin", 0, 1, 122, 40, true, false, true},
		{"third with scaled margin", 1, 1, 85, 28, true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setSearchOptionForTest(t, &v2RFPCutMiss, tc.scale)
			setSearchOptionForTest(t, &v2RFPReturn3, tc.third)
			pos, info := newProbcutContractStateForFEN(t, v2LMRTestFEN, 1)
			s := info.history.v2state()
			s.prepare(info)
			s.nmpMinPly = v2MaxPly
			info.evaluator.staticOracle = func(*Position) int { return tc.eval }
			if tc.hit {
				info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), EmptyMove, 0, 0, UpperBound, false)
			}
			score := s.search(pos, info, 1, 1, -1, 0, tc.cut)
			if (info.Nodes == 0) != tc.prunes || (tc.prunes && score != tc.want) {
				t.Fatalf("score=%d nodes=%d, want cutoff=%t score=%d", score, info.Nodes, tc.prunes, tc.want)
			}
		})
	}
}

func TestV2C2TTProbCutAll(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		toggle, margin, ttDepth, depth int
		check, cuts                    bool
	}{
		{"check disabled", 0, 190, 2, 6, true, false},
		{"check enabled", 1, 190, 2, 6, true, true},
		{"disabled parent", 1, 0, 2, 6, true, false},
		{"legacy floor", 0, 190, 0, 4, false, false},
		{"no floor", 1, 190, 0, 4, false, true},
		{"depth minus four still required", 1, 190, 1, 6, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setSearchOptionForTest(t, &v2TTPCAll, tc.toggle)
			setSearchOptionForTest(t, &v2TTProbCutMargin, tc.margin)
			fen := v2LMRTestFEN
			if tc.check {
				fen = "r3k3/pp6/8/8/8/8/6PP/4K2r w - - 0 1"
			}
			pos, info := newProbcutContractStateForFEN(t, fen, tc.depth)
			s := info.history.v2state()
			s.prepare(info)
			info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), EmptyMove, 300, int8(tc.ttDepth), LowerBound, false)
			score := s.search(pos, info, tc.depth, 1, 19, 20, false)
			if (score == 210 && info.Nodes == 0) != tc.cuts {
				t.Fatalf("score=%d nodes=%d, want shallow cutoff=%t", score, info.Nodes, tc.cuts)
			}
		})
	}
}
