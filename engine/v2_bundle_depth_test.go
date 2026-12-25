package engine

import (
	"bytes"
	"fmt"
	"slices"
	"testing"
)

func TestV2DepthProbe(t *testing.T) {
	v2EnsureLMR()
	info := new(SearchInfo)
	for _, c := range []struct {
		bound                NodeType
		score, d, old, bonus int
	}{
		{Exact, 11, 6, 400, 1024}, {LowerBound, 11, 5, 0, 512}, {LowerBound, 10, 6, 0, 512},
		{UpperBound, 11, 6, 400, 512}, {UpperBound, 11, 5, 0, 0}, {Exact, MATE_VALUE, 6, 400, 512}, {Exact, 10, 5, 0, 0},
	} {
		if v2LMRTTPvBonus(true, c.score > 10, c.d >= 6, false) != c.old || info.v2ProbeTTBonus(true, c.bound, c.score, 10, c.d, 6) != c.bonus || info.v2ProbeTTBonus(false, c.bound, c.score, 10, c.d, 6) != 0 {
			t.Fatal(c)
		}
	}
	for _, d := range []int{5, 6} {
		if info.v2ProbeTTBonus(true, Exact, 20, 10, d, 6) != 512*(1+b2i(d == 6)) || info.v2ProbeTTBonus(true, Exact, 20, 20, d, 5) != 512 {
			t.Fatal("sibling refresh")
		}
	}
	for _, x := range []int{v2NoEval, -v2Inf, v2Inf, MATE_IN_MAX, -MATE_IN_MAX} {
		if info.v2Ordinary(x) {
			t.Fatal(x)
		}
	}
	for _, c := range [][5]int{{0, 6, 2, 1374, 1683}, {0, 6, 3, 1683, 1683}, {0, 6, 5, 2073, 1683}, {0, 6, 6, 2212, 1683}, {1, 6, 6, 1177, 779}, {0, 64, 70, 8157, 2784}} {
		for j, mask := range []int{0, v2CDepthBase} {
			if r := v2ProbeTerms(mask, c[0], min(c[1], 63), c[2], 0, 0, 0, c[0] == 0, false, false); r != c[3+j] {
				t.Fatal(c, r)
			}
		}
	}
	for x, want := range map[int]int{0: 0, 1: 8, 40: 343, 59: 507, 60: 512, 220: 512} {
		for _, sign := range []int{-1, 1} {
			if v2ProbeTerms(v2CCorrRelief, 0, 5, 2, 0, 999, sign*x, true, false, false) != 1320-want {
				t.Fatal(x)
			}
		}
	}
	for h, want := range map[int]int{6145: 1024, -6145: -1024, -5: 0, 16384: 2730} {
		if v2ProbeTerms(v2CNoisyHist, 1, 6, 2, h, 0, 0, false, false, false) != 547-want || v2ProbeTerms(v2CNoisyHist, 0, 6, 2, h, 0, 0, true, false, false) != 1374-h*1024/18854 {
			t.Fatal(h)
		}
	}
	for j, delta := range []int{128, -256, 0, -384} {
		for _, q := range []bool{false, true} {
			if v2ProbeTerms(v2CNoisyNode, 0, 6, 2, 0, 0, 0, q, j&2 != 0, j&1 != 0) != 1374+delta*b2i(!q) {
				t.Fatal("bad-stage classification", j, q)
			}
		}
	}
	for r, p := range map[int]int{-2048: 6, -1024: 6, -1023: 5, -1: 5, 0: 5, 1023: 5, 1024: 4, 5120: 1} {
		if v2ProbeDepth(5, r, false, false, false) != p {
			t.Fatal(r)
		}
	}
	if v2ProbeDepth(5, -2048, true, false, false) != 7 || v2LMRWindowReduction(2, 0, -40, 0, false, false) != 0 || v2LMRWindowReduction(3, 0, -40, 0, false, false) != 160 {
		t.Fatal("extension or window")
	}
	setSearchOptionForTest(t, &v2LMRCapNewDepth, 1)
	if v2ProbeDepth(5, -2048, true, false, false) != 5 {
		t.Fatal("cap")
	}
	setSearchOptionForTest(t, &v2LRCorr, 256)
	if v2ProbeTerms(0, 0, 5, 2, 0, -40, 60, true, false, false) != 1280 || v2ProbeTerms(v2CCorrRelief, 0, 5, 2, 0, -40, 60, true, false, false) != 808 {
		t.Fatal("double correction")
	}
}

func TestV2DepthMasks(t *testing.T) {
	v2EnsureLMR()
	info := &SearchInfo{RootDepth: 8}
	s := new(v2State)
	for mask := 0; mask < 1024; mask++ {
		node := v2LMRNodeReduction(true, true, true, false) - v2LMRTTPvBonus(true, true, true, true)
		if node != 118 || v2PruningDepth(6, 1177, node) != 4 || v2NoisySEEThreshold(6, 1177, node, -6145) != -195 {
			t.Fatal("admission", node)
		}
		r := node + v2ProbeTerms(mask, 1, 6, 6, -6145, -60, -60, false, false, true) + v2LMRWindowReduction(6, 0, -20, -20, false, false)
		if mask&v2CTTPV != 0 {
			r += 400 - info.v2ProbeTTBonus(true, UpperBound, 20, 0, 6, 6)
		}
		want := 2241
		for bit, delta := range map[int]int{2: -112, 4: -398, 8: -512, 16: 238, 32: -256} {
			if mask&bit != 0 {
				want += delta
			}
		}
		if r != want || v2ProbeDepth(5, r, false, true, true) != 5-want/1024 {
			t.Fatal(mask, r, want)
		}
		z, v, extra := s.retryDepths(info, mask, 5, 1, -20, 0, 2)
		if z != 5+b2i(mask&64 != 0) || v != z || extra {
			t.Fatal(mask, z, v)
		}
		z, v, extra = s.retryDepths(info, mask, 4, 180, 0, 0, 2)
		if z != 5+b2i(mask&128 != 0) || extra != (mask&128 != 0) || v != z {
			t.Fatal(mask, z, v)
		}
		if v2RetryStep(mask, 3, 3, 11, 10, 40, false) != 531*b2i(mask&256 == 0) {
			t.Fatal(mask)
		}
	}
}

func TestV2DepthVerification(t *testing.T) {
	info := &SearchInfo{RootDepth: 8}
	s := new(v2State)
	for _, c := range [][3]int{{1, 4, 4}, {2, 4, 4}, {3, 4, 5}, {4, 4, 5}, {5, 5, 5}, {17, 5, 5}, {18, 5, 6}, {57, 5, 6}, {58, 6, 6}} {
		for j, mask := range []int{0, v2CRetryGap} {
			z, v, x := s.retryDepths(info, mask, 5, 10+c[0], 10, 0, 2)
			if z != c[j+1] || v != z || x {
				t.Fatal(c, z, v)
			}
		}
	}
	for _, c := range [][7]int{
		// root depth, ply, n, gap, extension, mask, target
		{8, 15, 4, 179, 0, 128, 5}, {8, 15, 4, 180, 0, 128, 6}, {8, 16, 4, 180, 0, 128, 5},
		{60, 113, 4, 180, 0, 128, 6}, {60, 114, 4, 180, 0, 128, 5}, {8, 2, 3, 180, 0, 128, 4},
		{8, 2, 4, 180, -1, 128, 5}, {8, 2, 4, 180, 1, 128, 5}, {8, 2, 67, 180, 0, 128, 67},
		{8, 2, 67, 180, 0, 192, 69}, {8, 2, 4, MATE_VALUE, 0, 192, 5},
	} {
		info.RootDepth = c[0]
		z, v, x := s.retryDepths(info, c[5], c[2], c[3], 0, c[4], c[1])
		if z != c[6] || v != z || x != (z == c[2]+2) {
			t.Fatal(c, z, v, x)
		}
	}
	for _, c := range [][3]int{{9, -836, -836}, {10, -836, -836}, {11, 721, 0}, {39, 721, 0}, {40, 721, 721}, {41, 721, 721}} {
		if v2RetryStep(0, 4, 4, c[0], 10, 40, true) != c[1] || v2RetryStep(256, 4, 4, c[0], 10, 40, true) != c[2] || v2RetryStep(256, 4, 3, c[0], 10, 11, true) != c[1] {
			t.Fatal(c)
		}
	}
	for score, want := range map[int]int{9: -1500, 40: 1716} {
		if v2RetryStep(256, 10, 4, score, 10, 40, true) != want {
			t.Fatal(score)
		}
	}
	setSearchOptionForTest(t, &v2BundleHistory, 255)
	pos := bundlePosition(t, s)
	m := adapterLegalMove(t, pos, "e2e4")
	cells := bundleCells(s, pos, m)
	for _, cell := range cells {
		*cell = 1000
	}
	step := v2RetryStep(256, 4, 4, 9, 10, 40, true)
	s.updateCont(6, m, step)
	for j, cell := range cells {
		if *cell != 1000-887*int16(b2i(j == 1 || j == 2)) {
			t.Fatal("canary", j, *cell)
		}
	}
	*cells[1] = 1000
	s.fr(5).cont = s.fr(6).cont
	s.updateCont(6, m, step)
	if *cells[1] != -728 {
		t.Fatal("aliased gravity")
	}
	s.fr(6).cont = nil
	*cells[1] = 1000
	s.updateCont(6, m, step)
	if *cells[1] != 113 {
		t.Fatal("nil K1 skipped K2")
	}
}

func TestV2DepthOption(t *testing.T) {
	t.Setenv("NGN_TUNABLES", "1")
	setSearchOptionForTest(t, &v2BundleHistory, 0)
	setSearchOptionForTest(t, &v2BundleDepth, 0)
	u := NewUCIEngine()
	e := u.searcher
	if err := e.ConfigureThreads(2); err != nil {
		t.Fatal(err)
	}
	e.NewGame()
	var out bytes.Buffer
	m := adapterLegalMove(t, newUCIStartingPosition(), "g1f3")
	for _, c := range []struct {
		k, arg string
		a, d   int
	}{
		{"Depth", "0", 0, 0}, {"Depth", "1023", 0, 1023}, {"Depth", "bad", 0, 1023}, {"Depth", "1024", 0, 1023}, {"History", "255", 255, 1023}, {"Depth", "512", 255, 512}, {"Depth", "-1", 255, 0}, {"History", "0", 0, 0},
	} {
		changed := v2BundleHistory != c.a || v2BundleDepth != c.d
		e.TTStore(777, m, 1, 3, Exact, false)
		for _, w := range e.configuredWorkers() {
			s := w.history.v2state()
			s.c8Busy = true
			s.hist.main[0][0][0][0] = 1
			s.corr.pawn[0][0] = 1
			s.evalCache[0].key = 1
			w.history.SetLastMovePlayed(m)
		}
		u.handleCommand("setoption name V2_Bundle"+c.k+" value "+c.arg, &out)
		if v2BundleHistory != c.a || v2BundleDepth != c.d {
			t.Fatal(c)
		}
		if _, _, _, _, hit, _ := e.TTProbe(777); hit == changed {
			t.Fatal("TT", c)
		}
		for _, w := range e.configuredWorkers() {
			s := w.history.v2state()
			if s.c8Busy == changed || int(s.hist.main[0][0][0][0]) != b2i(!changed) || int(s.corr.pawn[0][0]) != b2i(!changed) || int(s.evalCache[0].key) != b2i(!changed) || (w.history.GetLastMovePlayed() == m) == changed {
				t.Fatal("worker", c)
			}
		}
	}
	u.handleCommand("position startpos", &out)
	u.handleCommand("go infinite", &out)
	waitUCIRunning(t, u)
	u.handleCommand("setoption name V2_BundleDepth value 255", &out)
	if u.isSearching() || v2BundleDepth != 255 {
		t.Fatal("join")
	}
}

// Feed the observed child call into an actual first-quiet cutoff. Exact TT
// replies isolate it from deeper training. Revisit the position without TT.
func TestV2DepthOrder(t *testing.T) {
	for _, fixture := range []int{1, 2, 4, 8, 16, 32, 64, 128, 256, 512, -256} {
		bit := v2Abs(fixture)
		var baseline []bundlePick
		for _, mask := range []int{0, bit} {
			t.Run(fmt.Sprintf("%d/%d", fixture, mask), func(t *testing.T) {
				setSearchOptionForTest(t, &v2BundleDepth, mask)
				setSearchOptionForTest(t, &v2BundleHistory, 0)
				on := b2i(mask != 0)
				noisy := bit == 16 || bit == 32
				line := []string{"b1c3", "b8c6"}
				first, target := "d2d4", "e2e4"
				if fixture < 0 {
					first = "d2d3"
				}
				if noisy {
					line = []string{"e2e4", "d7d5"}
					first, target = "g1f3", "e4d5"
				}
				start := newUCIStartingPosition()
				var prev []Move
				for _, str := range line {
					m := adapterLegalMove(t, start, str)
					prev = append(prev, m)
					start.MakeMove(m)
				}
				pos, info := newProbcutContractStateForFEN(t, GenerateFEN(start), 8)
				info.RootDepth = 8
				s := info.history.v2state()
				s.prepare(info)
				for j, m := range prev {
					s.fr(j + 1).move = m
					s.fr(j + 1).cont = s.hist.continuation(m, false)
				}
				tt := adapterLegalMove(t, pos, first)
				m := adapterLegalMove(t, pos, target)
				d := 5
				if bit == 2 || bit == 4 || bit == 32 {
					d = 6
				}
				if bit == 512 {
					d = 7
				}
				cut := bit == 2 || noisy || bit == 512
				static := map[int]int{2: -64, 32: -50}[bit]
				corr := 0
				if bit == 8 {
					corr = 40
					s.corr.pawn[White][v2CorrKeysOf(&pos.Board).pawn] = 6827
				}
				info.evaluator.staticOracle = func(p *Position) int {
					if p.Turn() == Black {
						return -1
					}
					return static - corr
				}
				s.fr(0).staticEval = static - 1 + b2i(bit == 512)
				for _, q := range GenerateLegalMoves(pos) {
					if v2Quiet(q) {
						*s.mainEntryDirect(pos, White, q) = -1
					}
				}
				if !noisy {
					// The fast TT filter defers double pushes to generation. Seed the
					// requested first move above all other ordinary quiet keys as well.
					*s.mainEntryDirect(pos, White, tt) = 400
					*s.mainEntryDirect(pos, White, m) = 0
					if bit == 4 {
						for i, str := range []string{"g1f3", "a2a3", "h2h3"} {
							*s.mainEntryDirect(pos, White, adapterLegalMove(t, pos, str)) = int16(300 - 100*i)
						}
					}
				}
				key := s.key(pos.Hash(), pos.HalfMoveClock)
				switch bit {
				case 1:
					*s.mainEntryDirect(pos, White, tt) = -1
				case 2:
					info.tt.Set(key, tt, 1, 2, LowerBound, true)
				default:
					info.tt.Set(key, tt, 1, int8(d-1), UpperBound, false)
				}
				if bit == 16 {
					s.hist.capture[WhitePawn][D5][Pawn] = 6000
				}
				child := probcutChild(t, pos, m)
				x, y := adapterLegalMove(t, child, "a7a6"), adapterLegalMove(t, child, "h7h6")
				ply := 3
				seed := 1000
				switch bit {
				case 64:
					seed = 2800
				case 128:
					seed = 3500
				case 256:
					seed = 8000
					ply = 2
					child = pos
					x, y = m, tt
				}
				*s.mainEntryDirect(child, child.Turn(), y) = int16(seed)
				// Compare the same TT-free list before training and after undoing
				// just the history writes. Keep the real continuation context.
				saved := *s.fr(3)
				s.fr(3).move, s.fr(3).cont = m, s.hist.continuation(m, false)
				initial := bundleOrder(s, child, ply, EmptyMove, nil)
				*s.fr(3) = saved
				if mask == 0 {
					baseline = initial
				} else if baseline != nil && !slices.Equal(initial, baseline) {
					t.Fatal("different pre-training picker inputs")
				}
				untrained := new(v2History)
				*untrained = s.hist

				var calls []int
				var r, closed int
				var childKey uint64
				s.lmrProbeObserver = func(at, depth, n, p, reduction int) {
					if at == 2 && s.fr(3).move == m {
						r = reduction
					}
				}
				s.moveLoopObserver = func(at int) {
					if at == 2 && bit == 8 {
						if s.fr(at).corr != 40 {
							t.Fatal("lookup")
						}
						s.fr(at).corr = -200 // reused frame must not change the outer scalar
					}
				}
				s.searchObserver = func(at, dep, a, b int) {
					k := s.key(pos.Hash(), pos.HalfMoveClock)
					if at == 4 {
						if s.fr(4).move != x || s.fr(3).moveCount != 1 {
							t.Fatal("child first", s.fr(4).move.ToString())
						}
						info.tt.Set(k, EmptyMove, 0, 20, Exact, false)
						return
					}
					if at != 3 {
						return
					}
					if s.fr(3).move != m {
						if len(calls) > 0 {
							info.Stopped = true
							return
						}
						info.tt.Set(k, EmptyMove, 0, 20, Exact, false)
						return
					}
					calls = append(calls, dep)
					if a != -1 || b != 0 || s.fr(2).moveCount != 2+3*b2i(bit == 4)-b2i(bit == 1) {
						t.Fatal("context", a, b, s.fr(2).moveCount)
					}
					if bit == 256 || len(calls) == 1 && (bit == 64 || bit == 128) {
						score := map[int]int16{64: -18, 128: -180, 256: -1}[bit]
						info.tt.Set(k, EmptyMove, score, int8(dep), Exact, false)
						return
					}
					if s.c8Busy != (mask == 128) {
						t.Fatal("extra scope")
					}
					childKey = k
					// Discard the controlled first result before starting the retry.
					if len(calls) > 1 {
						info.tt.Clear()
					}
					info.tt.Set(k, x, 0, 2, UpperBound, false)
				}
				s.search(pos, info, d, 2, 0, 1, cut)
				if fixture < 0 && !s.pickers[0].ttYielded {
					t.Fatal("missing TT-first loser")
				}
				if s.c8Busy || s.top != 0 || info.evaluator.evaluationDepth() != 0 {
					t.Fatal("unwind")
				}
				if len(calls) == 0 {
					t.Fatal("missing target")
				}
				if bit != 256 {
					win, _, depth, _, hit, _ := info.tt.Get(childKey)
					if !hit || win != x {
						t.Fatal("missing close", calls, win.ToString())
					}
					closed = int(depth)
					expected := 3 + on
					switch bit {
					case 1:
						expected = 4 - on
					case 64:
						expected = 4 + on
					case 128:
						expected = 5 + on
					}
					if closed != expected || calls[len(calls)-1] != expected-b2i(mask == 512) {
						t.Fatal(calls, closed, expected, r)
					}
					s.fr(3).move = m
					s.fr(3).cont = s.hist.continuation(m, false)
				} else if !slices.Equal(calls, []int{3}) || info.Stopped || s.pickers[0].nQuiets != 2 {
					t.Fatal("skipped retry", calls)
				}
				order := bundleOrder(s, child, ply, EmptyMove, nil)
				var rx, ry, kx, ky int
				for idx, item := range order {
					if item.move == x {
						rx, kx = idx+1, int(item.key)
					}
					if item.move == y {
						ry, ky = idx+1, int(item.key)
					}
				}
				cells := func(q Move) [4]int16 {
					pc, to := q.MovingPiece(), q.Destination()
					return [4]int16{*s.mainEntryDirect(child, child.Turn(), q), s.contAt(ply, 1)[pc][to], s.contAt(ply, 2)[pc][to], s.hist.pawn[s.pawnBucket(child)][pc][to]}
				}
				t.Logf("seeded bit=%d C=%d r=%d calls=%v close=%d X=%s rank=%d key=%d M/K1/K2/W=%v Y=%s rank=%d key=%d M/K1/K2/W=%v", bit, mask, r, calls, closed, x.ToString(), rx, kx, cells(x), y.ToString(), ry, ky, cells(y))
				want := map[int]int{3: 0, 4: 2523, 5: 3188, 6: 3853}[closed]
				if bit == 256 {
					want = 4192 - 1004*on
					seed = 3793
				}
				if rx == 0 || ry == 0 || kx != want || ky != seed || (rx < ry) != (want > seed) {
					t.Fatal("inversion", want, seed)
				}
				s.hist = *untrained
				if restored := bundleOrder(s, child, ply, EmptyMove, nil); !slices.Equal(initial, restored) {
					t.Fatal("restoring history did not restore the original picker order and keys")
				}
			})
		}
	}
}

func TestV2DepthAttempts(t *testing.T) {
	t.Cleanup(v2EnsureLMR)
	setSearchOptionForTest(t, &v2LRQuietBase, 4096)
	setSearchOptionForTest(t, &v2LRPV, 0)
	setSearchOptionForTest(t, &v2BundleHistory, 255)
	setSearchOptionForTest(t, &v2BundleDepth, 1023)
	for _, once := range []int{0, 1} {
		for _, stop := range []string{"probe", "retry", "pv", "interior", "recovered", "budget"} {
			t.Run(fmt.Sprintf("%d/%s", once, stop), func(t *testing.T) {
				setSearchOptionForTest(t, &NodeCountOnce, once)
				pos, info, s := v2LMRTestState(t, 6)
				info.RootDepth = 8
				before, rep := snapshotPVPosition(pos), info.RepStackLen
				first, second := adapterLegalMove(t, pos, "h2h3"), adapterLegalMove(t, pos, "g2g3")
				key := s.key(pos.Hash(), pos.HalfMoveClock)
				info.tt.Set(key, first, 0, 4, UpperBound, false)
				*s.mainEntryDirect(pos, White, second) = 100
				k := new(v2ContTable)
				s.fr(6).cont = k
				s.fr(6).doubleExt = 2
				var calls []int
				recovered := false
				s.moveLoopObserver = func(at int) {
					if at == 6 && stop == "budget" && once == 1 {
						info.maxNodes, info.Nodes = 1, 1
					}
					if at == 7 && s.fr(7).move == second && stop == "recovered" {
						recovered = true
						info.Stopped = true
					}
				}
				s.searchObserver = func(at, d, a, b int) {
					if at != 7 || s.fr(7).move != second {
						return
					}
					calls = append(calls, d)
					j := len(calls)
					if j > 3 || s.fr(7).doubleExt != 2 || s.fr(6).moveCount != 2 || s.pickers[0].nQuiets != 2 || s.c8Busy != (j > 1) {
						t.Fatal("scope", calls, s.fr(6).moveCount, s.c8Busy)
					}
					if j > 1 {
						z, _, extra := s.retryDepths(info, 1023, 4, 200, 0, 0, 8)
						if z != 5 || extra || s.fr(7).priorRed != 0 {
							t.Fatal("nested extension")
						}
					}
					if j < 3 && (a != -11 || b != -10) || j == 3 && (a != -40 || b != -10) {
						t.Fatal("window", calls, a, b)
					}
					if stop == "recovered" {
						s.fr(6).staticEval = -1
						return
					}
					if j == 3 || j == 1 && stop == "probe" || j == 2 && stop == "retry" {
						info.Stopped = true
						return
					}
					score := 220
					if j == 2 {
						score = 40
						if stop == "interior" {
							score = 11
						}
					}
					info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), EmptyMove, int16(-score), 20, Exact, false)
				}
				if stop == "budget" && once == 0 {
					info.maxNodes = 1
				}
				s.search(pos, info, 6, 6, 10, 40, false)
				t.Logf("attempts=%v K1=%d", calls, k[WhitePawn][G3])
				want := map[string]int{"probe": 1, "retry": 2, "pv": 3, "interior": 3, "recovered": 1, "budget": 0}[stop]
				if !info.Stopped || len(calls) != want || s.c8Busy || s.fr(7).priorRed != 0 || s.nmpMinPly != 0 || recovered != (stop == "recovered") {
					t.Fatal("stop restoration", calls, recovered)
				}
				if want > 1 && calls[1] != 7 || want == 3 && calls[2] != 7 || int(k[WhitePawn][G3]) != v2HistBonus(7)*b2i(stop == "pv") {
					t.Fatal("verification credit")
				}
				if _, _, depth, _, _, _ := info.tt.Get(key); depth != 4 {
					t.Fatal("parent stored on stop")
				}
				bundleUnwound(t, s, pos, info, before, rep)
				s.c8Busy = true
				s.prepare(info)
				if s.c8Busy {
					t.Fatal("prepare")
				}
			})
		}
	}
}

func TestV2DepthNode(t *testing.T) {
	// Isolate the working depth from the independent first-move cut reduction.
	setSearchOptionForTest(t, &v2LRNoTTCutRed, 0)
	// Inspect the first child after early returns, recovery, and late IIR.
	for _, c := range []struct {
		name                                string
		mask, d, lost, parent, static, want int
	}{
		{"miss3", 1, 3, 0, 0, 0, 3}, {"miss4", 1, 4, 0, 0, 0, 3}, {"miss5", 1, 5, 0, 0, 0, 4},
		{"emptyHit", 1, 5, 0, 0, 0, 5}, {"earlyPV", 1, 5, 0, 0, 0, 5}, {"earlyCut", 1, 5, 0, 0, 0, 5},
		{"excluded", 1, 5, 0, 0, 0, 5}, {"cut", 1, 4, 0, 0, 0, 3}, {"pv", 1, 3, 0, 0, 0, 2},
		{"recover", 512, 2, 3, 20, -21, 3}, {"equal", 512, 2, 3, 20, -20, 2}, {"positive", 512, 2, 3, 20, -19, 2},
		{"missing", 512, 2, 3, v2NoEval, -21, 2}, {"floor", 512, 1, 3, 20, -21, 1}, {"small", 512, 2, 2, 20, -21, 2},
		{"consume", 512, 3, 3, 20, -21, 3}, {"retain", 512, 3, 3, 20, -21, 4}, {"legacy", 512, 2, 3, 20, -21, 2},
		{"ttCut", 512, 2, 3, 20, -21, 0}, {"pvChild", 512, 2, 3, 20, -21, 2}, {"excludeChild", 512, 2, 3, 20, -21, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			setSearchOptionForTest(t, &v2BundleDepth, c.mask)
			setSearchOptionForTest(t, &v2IIRPVDrop, b2i(c.name == "earlyPV"))
			setSearchOptionForTest(t, &v2IIRCutMode, b2i(c.name == "earlyCut"))
			setSearchOptionForTest(t, &v2Hindsight, b2i(c.name == "legacy"))
			pos, info, s := v2LMRTestState(t, 6)
			info.evaluator.staticOracle = func(*Position) int { return c.static }
			s.fr(1).staticEval = c.parent
			k := s.key(pos.Hash(), pos.HalfMoveClock)
			m := adapterLegalMove(t, pos, "h2h3")
			switch c.name {
			case "emptyHit":
				info.tt.Set(k, EmptyMove, 0, 1, UpperBound, false)
			case "retain", "pvChild":
				info.tt.Set(k, m, 1, 2, UpperBound, false)
			case "ttCut":
				info.tt.Set(k, m, 0, 2, Exact, false)
			case "excluded", "excludeChild":
				s.fr(2).excluded = m
				s.fr(2).staticEval = c.static
			}
			got := 0
			s.searchObserver = func(at, d, a, b int) {
				if at == 3 {
					got = d + 1
					info.Stopped = true
				}
			}
			beta := 1 + 10*b2i(c.name == "pv" || c.name == "pvChild")
			s.searchWithLoss(pos, info, c.d, 2, 0, beta, c.mask == 512 || c.name == "cut", c.lost)
			if got != c.want {
				t.Fatal("working depth", got, c.want)
			}
		})
	}
}

func TestV2DepthAdmission(t *testing.T) {
	for _, a := range []int{0, 255} {
		setSearchOptionForTest(t, &v2BundleHistory, a)
		s := new(v2State)
		pos := bundlePosition(t, s)
		tt := adapterLegalMove(t, pos, "g1f3")
		*s.mainEntryDirect(pos, White, adapterLegalMove(t, pos, "e2e4")) = 1379
		type snapshot struct {
			pick       bundlePick
			stage      v2Stage
			threats    uint64
			stat       int32
			depth, see int
			veto       bool
		}
		var base []snapshot
		for _, mask := range []int{0, 1, 2, 4, 8, 16, 32, 64, 128, 256, 512, 1023} {
			setSearchOptionForTest(t, &v2BundleDepth, mask)
			var p v2Picker
			s.pickerInit(&p, s.fr(6), tt)
			var rows []snapshot
			q := s.quietHistory(pos, 6)
			node := v2LMRNodeReduction(true, true, true, false) - v2LMRTTPvBonus(true, true, true, true)
			for {
				m := s.next(&p, pos, 6, false, nil, 6, 0)
				if m == EmptyMove {
					break
				}
				r := snapshot{pick: bundlePick{move: m}, stage: p.stage, threats: p.threats}
				if m == tt {
					r.stat = s.firstMoveStat(&p, pos, m, 6)
				} else if v2Quiet(m) {
					r.pick.history = p.hscore[p.idx-1]
					r.pick.key = p.scores[p.idx-1]
					r.depth = v2QuietPruningDepth(6, int(v2LMR[0][6][len(rows)+1]), node, int(r.pick.history))
					r.veto = q.pruneByContinuation(m.MovingPiece(), m.Destination(), r.depth, 4165)
				} else {
					r.see = v2NoisySEEThreshold(6, int(v2LMR[1][6][len(rows)+1]), node, s.captHist(m))
				}
				rows = append(rows, r)
			}
			if mask == 0 {
				base = rows
			} else if !slices.Equal(base, rows) {
				t.Fatal("picker drift", a, mask)
			}
		}
		t.Logf("A=%d identical %d picker and admission snapshots per mask", a, len(base))
	}
}

func TestV2DepthSharedPaths(t *testing.T) {
	setSearchOptionForTest(t, &v2BundleDepth, 1023)
	t.Run("restricted", TestV2BundleRestrictedAndInterrupted)
	t.Run("special", TestV2BundleSpecialMoves)
	t.Run("singular", TestV2BundleSingular)
	t.Run("buffers", TestV2BundleLimits)
	t.Run("TT", TestV2BundleTT)
}

func TestV2DepthIssuedMasks(t *testing.T) {
	masks := []int{0, 1023}
	for bit := 1; bit <= 512; bit *= 2 {
		masks = append(masks, bit, 1023^bit)
	}
	for _, mask := range masks {
		t.Run(fmt.Sprint(mask), func(t *testing.T) {
			setSearchOptionForTest(t, &v2BundleDepth, mask)
			pos, info, s := v2LMRTestState(t, 6)
			first, second := adapterLegalMove(t, pos, "h2h3"), adapterLegalMove(t, pos, "g2g3")
			info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), first, 1, 6, UpperBound, true)
			*s.mainEntryDirect(pos, White, second) = 100
			s.fr(0).staticEval = -1
			// Cut, improving, TT-PV with a deep upper bound, no check.
			r := 118 + 1374 - 5 + 309*b2i(mask&4 != 0) - 112*b2i(mask&2 != 0)
			seen := false
			s.lmrProbeObserver = func(ply, d, n, p, red int) {
				if ply != 2 || d != 6 || n != 5 || p != 5-r/1024 || red != r {
					t.Fatal(d, n, p, red, r)
				}
				seen = true
			}
			s.searchObserver = func(at, d, a, b int) {
				if at != 3 {
					return
				}
				if s.fr(3).move == second {
					if !seen || d != 5-r/1024 || a != -1 || b != 0 {
						t.Fatal("probe", d, a, b)
					}
					info.Stopped = true
				} else {
					info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), EmptyMove, 0, 10, Exact, false)
				}
			}
			s.search(pos, info, 6, 2, 0, 1, true)
			if !seen || !info.Stopped {
				t.Fatal("missing issued probe")
			}
		})
	}
}

func TestV2DepthNullStop(t *testing.T) {
	setSearchOptionForTest(t, &v2BundleDepth, 1023)
	setSearchOptionForTest(t, &v2RFPDepth, 0)
	pos, info, s := v2LMRTestState(t, 8)
	before, rep := snapshotPVPosition(pos), info.RepStackLen
	info.evaluator.staticOracle = func(*Position) int { return 100 }
	s.c8Busy = true
	s.searchObserver = func(at, d, a, b int) {
		if at == 3 {
			if !s.c8Busy || !s.fr(3).isNull || s.fr(3).cont != nil {
				t.Fatal("null descent")
			}
			info.Stopped = true
		}
	}
	s.search(pos, info, 8, 2, 0, 1, true)
	if !info.Stopped || !s.c8Busy || s.fr(3).isNull || s.nmpMinPly != 0 {
		t.Fatal("null restoration")
	}
	bundleUnwound(t, s, pos, info, before, rep)
}
