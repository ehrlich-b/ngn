package engine

import (
	"bytes"
	"strings"
	"testing"
)

func TestV2CuckooUCIOption(t *testing.T) {
	for _, setting := range []string{"0", "1"} {
		t.Setenv("NGN_TUNABLES", setting)
		var out bytes.Buffer
		NewUCIEngine().handleUCI(&out)
		const option = "option name V2_Cuckoo type spin default 0 min 0 max 1\n"
		if strings.Contains(out.String(), option) != (setting == "1") {
			t.Fatalf("unexpected V2_Cuckoo advertisement with NGN_TUNABLES=%s", setting)
		}
		t.Logf("NGN_TUNABLES=%s: advertised=%t", setting, setting == "1")
	}
}

func TestV2CuckooUpcomingRepetition(t *testing.T) {
	for _, tc := range []struct {
		name  string
		depth int
		beta  int
	}{
		{"search_cutoff", 2, -99},
		{"qsearch_cutoff", 0, -99},
		{"qsearch_tt", 0, 1},
		{"qsearch_pv", 0, 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pos, path := cuckooCycle(t)
			before := snapshotPVPosition(pos)
			for _, control := range []struct {
				option, boundary, want int
			}{
				{0, 0, -500},
				{1, 0, 0},
				{1, 1, -500},
			} {
				setSearchOptionForTest(t, &v2Cuckoo, control.option)
				_, info := newProbcutContractStateForFEN(t, "6rk/8/8/8/8/8/8/KR6 b - - 3 1", tc.depth)
				if err := info.evaluator.Reset(pos); err != nil {
					t.Fatal(err)
				}
				info.RepStack, info.RepStackLen = path.RepStack, path.RepStackLen
				s := info.history.v2state()
				info.cuckooStart = 2
				s.prepare(info)
				if info.cuckooStart != 0 {
					t.Fatal("prepare did not reset the repetition boundary")
				}
				info.cuckooStart = control.boundary
				key := s.key(pos.Hash(), pos.HalfMoveClock)
				info.tt.Set(key, EmptyMove, -500, 10, Exact, false)
				got := s.search(pos, info, tc.depth, 3, -100, tc.beta, false)
				t.Logf("option=%d boundary=%d score=%d", control.option, control.boundary, got)
				if got != control.want || info.Stopped {
					t.Fatalf("score=%d stopped=%t, want %d with search running", got, info.Stopped, control.want)
				}
				if info.RepStackLen != path.RepStackLen || info.cuckooStart != control.boundary {
					t.Fatal("search did not unwind repetition state")
				}
				assertPVPositionRestored(t, pos, before)
			}
		})
	}
}

func TestV2CuckooNullBoundary(t *testing.T) {
	setSearchOptionForTest(t, &v2Cuckoo, 1)
	setSearchOptionForTest(t, &v2RFPDepth, 0)
	const depth, ply = 5, 1
	pos, info, s := v2LMRTestState(t, depth)
	rootHash := pos.Hash()
	info.evaluator.staticOracle = func(p *Position) int {
		if p.Hash() == rootHash {
			return 100
		}
		return 0
	}
	info.RepStackLen, info.cuckooStart = 3, 1
	probes := 0
	s.searchObserver = func(at, _, _, _ int) {
		if at == ply+1 && s.fr(at).isNull {
			probes++
			if info.cuckooStart != 4 || info.cuckooStart != info.RepStackLen {
				t.Errorf("null child boundary=%d, stack length=%d, want both 4", info.cuckooStart, info.RepStackLen)
			}
		}
	}
	s.search(pos, info, depth, ply, -1, 0, true)
	t.Logf("null probes=%d restored boundary=%d stack length=%d", probes, info.cuckooStart, info.RepStackLen)
	if probes != 1 || info.cuckooStart != 1 || info.RepStackLen != 3 {
		t.Fatal("null search did not exercise and restore the boundary")
	}
}

func TestV2CuckooSearchPreservesEntryPV(t *testing.T) {
	for _, tc := range []struct {
		name   string
		option int
	}{
		{"disabled", 0},
		{"enabled", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setSearchOptionForTest(t, &v2Cuckoo, tc.option)
			const depth, ply, alpha, beta = 2, 3, -100, 1
			pos, path := cuckooCycle(t)
			_, info := newProbcutContractStateForFEN(t, "6rk/8/8/8/8/8/8/KR6 b - - 3 1", depth)
			if err := info.evaluator.Reset(pos); err != nil {
				t.Fatal(err)
			}
			info.RepStack, info.RepStackLen = path.RepStack, path.RepStackLen
			s := info.history.v2state()
			s.prepare(info)
			info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), EmptyMove, -500, 10, Exact, false)

			score := s.search(pos, info, depth, ply, alpha, beta, false)
			t.Logf("V2_Cuckoo=%d score=%d", tc.option, score)
			if info.Stopped || score != 0 {
				t.Fatalf("score=%d stopped=%t, want a draw with search running", score, info.Stopped)
			}
		})
	}
}

func TestV2CuckooQSearchPreservesEntryPV(t *testing.T) {
	for _, tc := range []struct {
		name   string
		option int
		want   int
	}{
		{"disabled", 0, 500},
		{"enabled", 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setSearchOptionForTest(t, &v2Cuckoo, tc.option)
			const depth, ply, alpha, beta, ttScore = 0, 3, -100, 1, 500
			pos, path := cuckooCycle(t)
			_, info := newProbcutContractStateForFEN(t, "6rk/8/8/8/8/8/8/KR6 b - - 3 1", depth)
			if err := info.evaluator.Reset(pos); err != nil {
				t.Fatal(err)
			}
			info.RepStack, info.RepStackLen = path.RepStack, path.RepStackLen
			s := info.history.v2state()
			s.prepare(info)
			info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), EmptyMove, ttScore, 10, Exact, false)

			// Both cases must reach static evaluation, even after raising alpha.
			evaluated := false
			info.evaluator.staticOracle = func(*Position) int {
				evaluated = true
				return 0
			}
			score := s.search(pos, info, depth, ply, alpha, beta, false)
			t.Logf("V2_Cuckoo=%d score=%d evaluated=%t", tc.option, score, evaluated)
			if !evaluated || info.Stopped || score != tc.want {
				t.Fatalf("score=%d evaluated=%t stopped=%t, want score %d after evaluation with search running", score, evaluated, info.Stopped, tc.want)
			}
		})
	}
}
