package engine

import "testing"

func TestV2SEv2(t *testing.T) {
	setSearchOptionForTest(t, &v2NMPAllNodes, 0)
	setSearchOptionForTest(t, &v2RFPDepth, 0)
	const ply, ttScore = 1, 100
	for _, tc := range []struct {
		name                  string
		option, depth, margin int
		ttPv                  bool
		beta, excludedScore   int
		wantProbe, wantReturn int
		wantChildDepth        int
	}{
		{"legacy gate", 0, 5, 28, false, 80, 400, 0, 0, 4},
		{"legacy margin", 0, 6, 52, true, 80, 400, 93, 93, -1},
		{"new gate and fail-soft multi-cut", 1, 4, 28, false, 80, 400, 99, 400, -1},
		{"TT PV gate", 1, 4, 28, true, 80, 400, 0, 0, 3},
		{"TT PV margin", 1, 5, 28, true, 80, 400, 95, 400, -1},
		{"tuned margin", 1, 5, 52, true, 80, 400, 93, 400, -1},
		{"singular depth bump", 1, 4, 28, false, 80, 50, 99, 0, 6},
		{"negative extension reaches qsearch", 1, 4, 28, false, 100, 99, 99, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setSearchOptionForTest(t, &v2SEv2, tc.option)
			setSearchOptionForTest(t, &v2SEv2Margin, tc.margin)
			pos, info, s := v2LMRTestState(t, tc.depth)
			info.evaluator.staticOracle = func(*Position) int { return 0 }
			move := adapterLegalMove(t, pos, "h2h3")
			info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), move, ttScore, int8(tc.depth-1), LowerBound, tc.ttPv)
			probes, probeBeta, childDepth := 0, 0, -1
			s.searchObserver = func(at, d, alpha, beta int) {
				if at == ply && s.fr(at).excluded == move {
					probes++
					probeBeta = beta
					if d != (tc.depth-1)/2 || alpha != beta-1 {
						t.Fatalf("excluded search depth=%d window=[%d,%d]", d, alpha, beta)
					}
				}
				if at == ply+1 {
					if s.fr(ply).excluded == move {
						// Give every alternative a known fail-soft score.
						info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), EmptyMove, int16(-tc.excludedScore), 20, Exact, false)
					} else if s.fr(at).move == move && childDepth == -1 {
						childDepth = d
					}
				}
			}
			score := s.search(pos, info, tc.depth, ply, tc.beta-1, tc.beta, false)
			t.Logf("probes=%d probe beta=%d returned score=%d TT child depth=%d", probes, probeBeta, score, childDepth)
			if probes != b2i(tc.wantProbe != 0) || probeBeta != tc.wantProbe {
				t.Fatalf("wrong probe count or beta, want beta=%d", tc.wantProbe)
			}
			if childDepth != tc.wantChildDepth {
				t.Fatalf("TT child depth=%d, want %d", childDepth, tc.wantChildDepth)
			}
			if tc.wantReturn != 0 && score != tc.wantReturn {
				t.Fatalf("multi-cut returned %d, want %d", score, tc.wantReturn)
			}
		})
	}
}
