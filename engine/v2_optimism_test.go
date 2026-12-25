package engine

import "testing"

func TestV2OptimismIterations(t *testing.T) {
	setSearchOptionForTest(t, &v2Optimism, 60)
	for _, sign := range []int{1, -1} {
		pos, info := newProbcutContractStateForFEN(t, pvStartFEN, 3)
		s := info.history.v2state()
		stm := pos.Turn()
		value := 120 * sign
		info.evaluator.staticOracle = func(p *Position) int {
			if p.Turn() == stm {
				return value
			}
			return -value
		}
		for _, limit := range []int{3, 1} {
			count, average := 0, 0
			v2IterativeDeepening(pos, limit, func(info *SearchInfo) {
				want := 60 * average / (v2Abs(average) + 43)
				if s.optimism[stm] != want || s.optimism[stm.Other()] != -want || (count > 0 && sign*want <= 0) {
					t.Fatalf("iteration %d average %d: optimism %v, want %d for %v", count+1, average, s.optimism, want, stm)
				}
				t.Logf("iteration %d prior average %d optimism %d score %d", count+1, average, want, info.BestScore)
				if count == 0 {
					average = info.BestScore
				} else {
					average = (average + info.BestScore) / 2
				}
				count++
				value += 30 * sign
			}, info)
			if count != limit {
				t.Fatalf("completed %d iterations, want %d", count, limit)
			}
		}
	}
}

func TestV2OptimismRawCache(t *testing.T) {
	for _, quiescence := range []bool{false, true} {
		pos, info := newProbcutContractStateForFEN(t, pvStartFEN, 1)
		s := info.history.v2state()
		s.prepare(info)
		key := s.key(pos.Hash(), pos.HalfMoveClock)
		index := key & (1<<v2EvalCacheBits - 1)
		info.evaluator.staticOracle = func(*Position) int { return 25 }
		for _, opt := range []int{17, -21} {
			s.optimism[pos.Turn()] = opt
			if quiescence {
				s.qsearch(pos, info, 0, -v2Inf, v2Inf)
			} else {
				s.search(pos, info, 1, 0, -v2Inf, v2Inf, false)
			}
			if got := s.fr(0).staticEval; got != 25+opt {
				t.Fatalf("qsearch=%v: static eval %d, want %d", quiescence, got, 25+opt)
			}
			if entry := s.evalCache[index]; entry.key != key || entry.eval != 25 {
				t.Fatalf("qsearch=%v: cache entry %+v, want raw eval 25", quiescence, entry)
			}
			t.Logf("qsearch=%v optimism=%d static=%d cached=%d", quiescence, opt, s.fr(0).staticEval, s.evalCache[index].eval)
		}
	}
}

func TestV2AlphaRaiseDrop(t *testing.T) {
	setSearchOptionForTest(t, &v2AlphaRaise, 1)
	setSearchOptionForTest(t, &v2AlphaRaiseMaxD, 14)
	for _, drop := range []int{1, 2} {
		setSearchOptionForTest(t, &v2AlphaRaiseDrop, drop)
		for _, depth := range []int{2, 3, 13, 14} {
			want := depth
			if depth > 2 && depth < 14 {
				want -= drop
			}
			if got := v2DepthAfterAlphaRaise(depth, 30, false); got != want {
				t.Fatalf("depth %d drop %d: got %d, want %d", depth, drop, got, want)
			}
			t.Logf("depth %d drop %d gives %d", depth, drop, want)
		}
	}
}
