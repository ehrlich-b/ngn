package engine

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"testing"
)

const (
	pruneStart = "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1"
	pruneTake  = "4k3/8/8/3r4/2P5/8/8/4K1N1 w - - 0 1"
	pruneLoss  = "k7/8/1p3p2/p3n3/8/8/8/R3R2K w - - 0 1"
)

func pruneState(t *testing.T, fen string, d, raw int) (*Position, *SearchInfo, *v2State) {
	t.Helper()
	pos, info := newProbcutContractStateForFEN(t, fen, d)
	info.evaluator.staticOracle = func(*Position) int { return raw }
	s := info.history.v2state()
	s.prepare(info)
	return pos, info, s
}

func TestV2PruneReset(t *testing.T) {
	setSearchOptionForTest(t, &v2BundleHistory, 0)
	setSearchOptionForTest(t, &v2BundlePrune, 0)
	t.Setenv("NGN_TUNABLES", "1")
	u := NewUCIEngine()
	var out bytes.Buffer
	u.handleCommand("uci", &out)
	if strings.Count(out.String(), "option name V2_BundlePrune type spin default 0 min 0 max 1023\n") != 1 {
		t.Fatal("spin")
	}
	e := u.searcher
	if err := e.ConfigureThreads(2); err != nil {
		t.Fatal(err)
	}
	e.NewGame()
	for _, tc := range []struct {
		name, arg string
		a, b      int
	}{
		{"Prune", "1", 0, 1}, {"History", "255", 255, 1}, {"Prune", "1024", 255, 1023}, {"Prune", "bad", 255, 1023}, {"Prune", "1023", 255, 1023}, {"Prune", "4096", 255, 1023}, {"Prune", "0", 255, 0}, {"Prune", "-1", 255, 0}, {"History", "0", 0, 0},
	} {
		changed := v2BundleHistory != tc.a || v2BundlePrune != tc.b
		e.TTStore(42, EmptyMove, 17, 3, Exact, false)
		for _, w := range e.configuredWorkers() {
			s := w.history.v2state()
			s.corr.contPair = new(v2CorrPairTable)
			s.corr.contPair[1][WhitePawn][A4][BlackPawn][B5] = 7
			s.corr.pawn[0][0], s.hist.main[0][G1][F3][0], s.evalCache[0].key = 7, 7, 7
		}
		out.Reset()
		u.handleCommand("setoption name V2_Bundle"+tc.name+" value "+tc.arg, &out)
		u.handleCommand("getoption name V2_BundlePrune", &out)
		if !strings.Contains(out.String(), fmt.Sprintf("V2_BundlePrune = %d\n", tc.b)) || v2BundleHistory != tc.a {
			t.Fatal(tc, out.String())
		}
		if _, _, _, _, ok, _ := e.TTProbe(42); ok == changed {
			t.Fatal(tc, "TT")
		}
		for _, w := range e.configuredWorkers() {
			s := w.history.v2state()
			want := int16(7 * b2i(!changed))
			if s.corr.pawn[0][0] != want || s.hist.main[0][G1][F3][0] != want || s.evalCache[0].key != uint64(want) {
				t.Fatal(tc, "worker")
			}
			if table := s.corr.contPair; table != nil {
				if table[1][WhitePawn][A4][BlackPawn][B5] != want {
					t.Fatal(tc, "pair")
				}
				if changed {
					for i := range table {
						for j := range table[i] {
							for k := range table[i][j] {
								if table[i][j][k] != (v2ContTable{}) {
									t.Fatal("dirty pair")
								}
							}
						}
					}
				}
			} else if !changed {
				t.Fatal("spurious reset")
			}
		}
	}
	u.handleCommand("go infinite", &out)
	waitUCIRunning(t, u)
	u.handleCommand("setoption name V2_BundlePrune value 1023", &out)
	if u.isSearching() || v2BundlePrune != 1023 {
		t.Fatal("join")
	}
}

func TestV2PrunePairs(t *testing.T) {
	setSearchOptionForTest(t, &v2BundlePrune, 1)
	_, info, s := v2LMRTestState(t, 4)
	pos := bundlePosition(t, s)
	k := v2CorrKeysOf(&pos.Board)
	c := &s.corr
	for i := 0; i < 4; i++ {
		s.fr(i).move = s.fr(i + 1).move
	}
	s.fr(1).inCheck = true
	m := s.corrMoves(3)
	if m.fourth != s.fr(0).move || m.fourth == EmptyMove || s.corrMoves(2).fourth != EmptyMove {
		t.Fatal("sentinel")
	}
	for i := 0; i < 4; i++ {
		f := s.fr(i)
		old := f.move
		f.move = EmptyMove
		if s.corrMoves(3).fourth != EmptyMove {
			t.Fatal("empty", i)
		}
		f.move, f.isNull = old, true
		if s.corrMoves(3).fourth != EmptyMove {
			t.Fatal("null", i)
		}
		f.isNull = false
	}
	if c.correction(White, &k, m) != 0 || c.contPair != nil {
		t.Fatal("eager")
	}
	c.train(White, &k, m, 100, 4)
	a, b := c.pair(White, m.second, m.latest), c.pair(White, m.fourth, m.latest)
	if *a != 100 || *b != 50 {
		t.Fatal("first write")
	}
	c.clear()
	*a, *b = 4096, -4096
	for mask, want := range []int{64, 32, 54, 27} {
		v2BundlePrune = mask
		for _, sign := range []int{1, -1} {
			*a, *b = int16(sign*4096), int16(-sign*4096)
			if got := c.correction(White, &k, s.corrMoves(3)); got != want*sign {
				t.Fatal(mask, got)
			}
		}
	}
	v2BundlePrune = 1
	*a, *b = 4096, 0
	if c.correction(White, &k, m) != 48 {
		t.Fatal("zero cell still gets share")
	}
	s.fr(0).move = NewMove(H2, m.second.Destination(), m.second.MovingPiece(), NoPiece, NoType, 0)
	alias := s.corrMoves(3)
	if alias.fourth != EmptyMove || c.correction(White, &k, alias) != 64 {
		t.Fatal("alias")
	}
	c.train(White, &k, alias, -3000, 4)
	if *a != 1024 {
		t.Fatal("double write", *a)
	}
	for _, tc := range []struct {
		x, y    int16
		diff, d int
		u, v    int16
	}{
		{4096, 4096, -3000, 4, 1024, 2560}, {4096, -4096, -7, 3, 4089, -4097}, {8192, 8192, 3000, 4, 8192, 8192}, {-8192, -8192, -3000, 4, -8192, -8192},
	} {
		*a, *b = tc.x, tc.y
		c.train(White, &k, m, tc.diff, tc.d)
		if *a != tc.u || *b != tc.v || *c.pair(Black, m.second, m.latest) != 0 {
			t.Fatal(tc, *a, *b)
		}
	}
	c.clear()
	*b = 4096
	if c.value(White, &k, m.latest, m.fourth) != 64 {
		t.Fatal("shared storage")
	}
	s.prepare(info)
	if *b != 4096 || c.contPair == nil {
		t.Fatal("prepare")
	}
	setSearchOptionForTest(t, &v2CorrContPair, 0)
	v2BundlePrune = 1023
	s.prepare(info)
	c.train(White, &k, m, 1, 4)
	if c.contPair != nil {
		t.Fatal("disabled")
	}
}

func TestV2PruneMix(t *testing.T) {
	setSearchOptionForTest(t, &v2BundlePrune, 0)
	pos, info, s := v2LMRTestState(t, 4)
	k := v2CorrKeysOf(&pos.Board)
	c := &s.corr
	cells := []*int16{&c.pawn[White][k.pawn], &c.npW[White][k.npW], &c.npB[White][k.npB]}
	for _, mask := range []int{0, 2} {
		v2BundlePrune = mask
		c.clear()
		for i, e := range cells {
			*e = 8192
			want := 32 + 16*b2i(i == 0)
			if mask != 0 {
				want = 37
			}
			if c.value(White, &k, 0, 0) != want || c.value(Black, &k, 0, 0) != 0 {
				t.Fatal(i, mask)
			}
			*e = 0
		}
		for _, e := range cells {
			*e = 8192
		}
		if c.value(White, &k, 0, 0) != 112 {
			t.Fatal("normalization")
		}
		for _, sign := range []int{1, -1} {
			for i := 0; i < 8; i++ {
				c.update(White, &k, NewMove(A7, A6, BlackPawn, 0, 0, 0), NewMove(B2, B3, WhitePawn, 0, 0, 0), sign*4096, 4)
			}
			if got := c.value(White, &k, NewMove(A7, A6, BlackPawn, 0, 0, 0), NewMove(B2, B3, WhitePawn, 0, 0, 0)); got != sign*(220-9*b2i(mask != 0)) {
				t.Fatal(got)
			}
		}
	}
	c.clear()
	key := s.key(pos.Hash(), pos.HalfMoveClock)
	s.evalCache[key&(1<<v2EvalCacheBits-1)] = v2EvalEntry{key: key, eval: 42}
	for _, mask := range []int{0, 2, 0} {
		v2BundlePrune = mask
		*cells[0] = 8192
		s.qsearch(pos, info, 2, -502, -500)
		if s.fr(2).staticEval != 90-11*b2i(mask != 0) || *cells[0] != 8192 {
			t.Fatal("stand pat", s.fr(2).staticEval)
		}
	}
}

func TestV2PruneQuiet(t *testing.T) {
	setSearchOptionForTest(t, &v2BundlePrune, 12)
	setSearchOptionForTest(t, &v2BundleHistory, 0)
	for _, tc := range []struct{ j, h, want int }{{2, -319, -100}, {2, -320, -99}, {2, 4096, -168}, {2, -4096, -40}, {2, 10000, -168}, {2, -10000, -40}, {0, -64, 0}, {0, 64, -1}, {0, -63, 0}} {
		if v2QuietSEEThreshold(tc.j, tc.h, true) != tc.want || v2QuietSEEThreshold(tc.j, tc.h, false) != -26*tc.j*tc.j {
			t.Fatal(tc)
		}
	}
	if int64(v2QuietSEEThreshold(10000, 4096, true)) != max(int64(math.MinInt), int64(-2600000064)) {
		t.Fatal("overflow")
	}
	p := v2Picker{idx: 1}
	for d := 1; d <= 5; d++ {
		p.short[0] = int32(-2560 * d)
		if p.rejectHistory(-30000, d, true) != (d > 4) {
			t.Fatal("equality", d)
		}
		p.short[0]--
		if p.rejectHistory(0, d, true) != (d <= 4) || p.rejectHistory(0, d, false) {
			t.Fatal("boundary", d)
		}
	}
	setSearchOptionForTest(t, &v2HistPruneLMR, 1)
	if p.rejectHistory(0, 1, true) {
		t.Fatal("alternate")
	}
	for _, mask := range []int{0, 1, 2, 4, 8, 16, 32, 255} {
		v2BundleHistory = mask
		s := new(v2State)
		pos := bundlePosition(t, s)
		tt := adapterLegalMove(t, pos, "g1f3")
		var buf [256]Move
		n := generateQuietsIntoBuffer(pos, buf[:])
		want := map[Move][3]int32{}
		for i, m := range buf[:n] {
			if m == tt {
				continue
			}
			cells := bundleCells(s, pos, m)
			for j, e := range cells {
				*e = int16(i%3*20 + j)
			}
		}
		s.pickerInit(&p, s.fr(6), tt)
		if s.next(&p, pos, 6, false, nil, 5, 0) != tt {
			t.Fatal("TT")
		}
		frozen := bundleOrder(s, pos, 6, tt, nil)
		for _, pick := range frozen[1:] {
			if !v2Quiet(pick.move) {
				continue
			}
			e := bundleCells(s, pos, pick.move)
			want[pick.move] = [3]int32{pick.key, pick.history, int32(*e[0]) + int32(*e[1]) + int32(*e[2])}
		}
		for {
			m := s.next(&p, pos, 6, false, nil, 5, 0)
			if m == EmptyMove {
				break
			}
			if !v2Quiet(m) {
				continue
			}
			i := p.idx - 1
			if m == tt || want[m] != [3]int32{p.scores[i], p.hscore[i], p.short[i]} {
				t.Fatal(mask, m, i)
			}
			delete(want, m)
			if i == 0 {
				s.hist.clear()
				bundleOrder(s, pos, 6, 0, nil)
			}
		}
		if len(want) != 0 {
			t.Fatal("missing quiet")
		}
		q := s.quietHistory(pos, 6)
		for _, sign := range []int{1, -1} {
			for _, th := range []uint64{0, 1 << G1, 1 << F3, 1<<G1 | 1<<F3} {
				q.main[G1][F3][v2HistoryThreatIndex(th, G1, F3)] = int16(sign * 16384)
				q.cont1[WhiteKnight][F3], q.cont2[WhiteKnight][F3] = int16(sign*16384), int16(sign*16384)
				var short int32
				q.scoreQuiet(th, WhiteKnight, G1, F3, mask, &short)
				if int(short) != sign*49152 {
					t.Fatal("width")
				}
			}
		}
	}
}

func TestV2PruneTrend(t *testing.T) {
	setSearchOptionForTest(t, &v2BundlePrune, 48)
	for _, tc := range []struct{ g, want int }{{-300, 1}, {-256, 1}, {-11, 24}, {-10, 25}, {0, 25}, {1, 25}, {10, 25}, {11, 26}, {256, 49}, {300, 49}} {
		for _, e2 := range []int{0, v2NoEval} {
			i, d := v2Improvement(tc.g, e2, 300*b2i(e2 == 0))
			if i != (tc.g > 0) || d != tc.want {
				t.Fatal(tc, i, d)
			}
		}
	}
	if i, d := v2Improvement(0, v2NoEval, v2NoEval); !i || d != 50 {
		t.Fatal(i, d)
	}
	if v2RFPMarginWithDiscount(1, 0, 0, 49, true) != 0 || v2RFPMarginWithDiscount(4, 0, 0, 25, false) != 183 {
		t.Fatal("margin")
	}
	if v2NullReduction(14, 772, false) != 10 || v2NullReduction(14, 772, true) != 11 {
		t.Fatal("cap")
	}
	setSearchOptionForTest(t, &v2NMPBase, 1)
	if v2NullReduction(1, 0, false) != 1 {
		t.Fatal("floor")
	}
}

// A paired picker observation keeps both legal moves present even when
// one was rejected or the entire ordinary loop was bypassed.
type pruneRank struct{ rank, key, h, short, main int }

func pruneRanks(t *testing.T, s *v2State, pos *Position, ply int, tt, x, y Move) [2]pruneRank {
	t.Helper()
	var r [2]pruneRank
	var p v2Picker
	s.pickerInit(&p, s.fr(ply), tt)
	for rank := 1; ; rank++ {
		m := s.next(&p, pos, ply, false, nil, 5, 0)
		if m == EmptyMove {
			break
		}
		if m != x && m != y {
			continue
		}
		i := p.idx - 1
		q := s.quietHistory(pos, ply)
		var short int32
		q.scoreQuiet(p.threats, m.MovingPiece(), m.Source(), m.Destination(), 0, &short)
		if v2BundlePrune&v2BShortVeto != 0 && p.short[i] != short {
			t.Fatal("detached")
		}
		r[b2i(m == y)] = pruneRank{rank, int(p.scores[i]), int(p.hscore[i]), int(short), int(*s.mainEntryDirect(pos, pos.Turn(), m))}
	}
	if r[0].rank == 0 || r[1].rank == 0 {
		t.Fatal("missing comparison")
	}
	return r
}

// Prime only the made capture's quiescence lookup. A subsequent main
// confirmation must still request its own depth.
func prunePrime(t *testing.T, s *v2State, pos *Position, info *SearchInfo, m Move, score int) {
	t.Helper()
	ep, tag, hc, ok := pos.MakeMove(m)
	if !ok {
		t.Fatal("prime", m)
	}
	info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), EmptyMove, int16(-score), 0, Exact, false)
	pos.UnMakeMove(m, tag, ep, hc)
}

func prunePrevious(t *testing.T, bit int) ([2]pruneRank, [2]pruneRank) {
	parent := newUCIStartingPosition()
	var moves [4]Move
	for i, uci := range []string{"e2e4", "e7e5", "g1f3", "b8c6"} {
		moves[i] = adapterLegalMove(t, parent, uci)
		if i < 3 {
			parent.MakeMove(moves[i])
		}
	}
	x, y := moves[3], adapterLegalMove(t, parent, "g8f6")
	child := n3cPosition(t, GenerateFEN(parent))
	child.MakeMove(x)
	pos, info, s := pruneState(t, GenerateFEN(child), 2, -42*b2i(bit == 2))
	for i, m := range moves {
		f := s.fr(i + 1)
		f.move, f.cont = m, s.hist.continuation(m, false)
	}
	s.fr(3).staticEval = 0
	f := s.fr(4)
	f.mainHist = s.mainEntryDirect(parent, Black, x)
	if bit == 1 {
		*s.mainEntryDirect(parent, Black, y) = -96
		s.corr.contPair = new(v2CorrPairTable)
		*s.corr.pair(White, moves[0], x) = 8192
	} else {
		s.corr.pawn[White][v2CorrKeysOf(&pos.Board).pawn] = 8192
	}
	before := pruneRanks(t, s, parent, 3, 0, x, y)
	// RFP finishes the child after the eval-delta step without other learning.
	s.search(pos, info, 2, 4, -301, -300, false)
	after := pruneRanks(t, s, parent, 3, 0, x, y)
	want := map[int][2]int{1: {0, -192}, 2: {-36, 30}}[bit][b2i(v2BundlePrune != 0)]
	if after[0].main != want || info.LegalChildren != 0 {
		t.Fatal("prior write", after, f.staticEval)
	}
	t.Logf("X=b8c6 Y=g8f6 corr=%d static=%d eval-delta=%d", f.corr, f.staticEval, *f.mainHist)
	return before, after
}

func pruneOrdinary(t *testing.T, bit int) ([2]pruneRank, [2]pruneRank) {
	const ply = 6
	fen, d, raw, cut := pruneStart, 4, 160, false
	xs, ys, us := "g1f3", "b1c3", ""
	switch bit {
	case 4:
		d, raw, us = 2, 0, "e2e3" // Double pushes are deferred by moveIsPseudoLegal.
	case 8:
		fen, raw, us, xs, ys = "4k3/8/8/3p4/8/8/4P3/4K1N1 w - - 0 1", 0, "e1d1", "e2e4", "g1f3"
	case 32:
		d, raw, cut = 6, 20, true
	case 64, 256, 512:
		fen, d, raw, cut, ys = pruneTake, map[int]int{64: 5, 256: 4, 512: 6}[bit], -20, bit != 64, "g1h3"
	case 128:
		fen, d, raw, cut, xs, ys = pruneLoss, 5, 443, true, "h1h2", "h1g1"
	}
	pos, info, s := pruneState(t, fen, d, raw)
	snap, rep := snapshotPVPosition(pos), info.RepStackLen
	x, y := adapterLegalMove(t, pos, xs), adapterLegalMove(t, pos, ys)
	s.fr(5).staticEval, s.fr(4).staticEval = -raw, raw-b2i(bit != 32)
	key := s.key(pos.Hash(), pos.HalfMoveClock)
	var tt Move
	if us != "" {
		tt = adapterLegalMove(t, pos, us)
		info.tt.Set(key, tt, 0, 1, LowerBound, false)
		for _, i := range []int{6, 5, 3} {
			s.fr(i).cont = new(v2ContTable)
		}
	}
	for _, m := range GenerateLegalMoves(pos) {
		if v2Quiet(m) {
			*s.mainEntryDirect(pos, White, m) = int16(-1000 - 1000*b2i(us != ""))
		} else {
			prunePrime(t, s, pos, info, m, 193)
		}
	}
	mx, my := s.mainEntryDirect(pos, White, x), s.mainEntryDirect(pos, White, y)
	*mx, *my = 0, 100
	switch bit {
	case 4:
		*mx, *my = -5121, 800
		s.fr(3).cont[WhiteKnight][F3] = 12000
	case 8:
		*mx, *my = -320, -400
	case 128:
		info.tt.Set(key, 0, -20, 1, UpperBound, false)
	}
	before := pruneRanks(t, s, pos, ply, tt, x, y)
	p := &s.pickers[0]
	var calls []string
	confirm, nullDepth := -1, -10
	s.searchObserver = func(at, depth, alpha, beta int) {
		if at == ply {
			return
		}
		if at != ply+1 {
			t.Fatal("unexpected descent")
		}
		m := s.fr(at).move
		v := -1
		switch {
		case s.fr(at).isNull:
			nullDepth = depth
			if depth <= 0 {
				v = 0
			}
		case alpha == -193:
			confirm = depth
			v = 193
			if bit == 512 && depth == 1 {
				v = 192
			}
		case m == x || us != "" && m == y:
			v = 0
		}
		calls = append(calls, fmt.Sprintf("%s d%d [%d,%d] parent=%d", m.ToString(), depth, alpha, beta, v))
		info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), 0, int16(-v), 20, Exact, false)
	}
	score := s.search(pos, info, d, ply, -1, 0, cut)
	after := pruneRanks(t, s, pos, ply, 0, x, y)
	stored, z, depth, bound, hit, _ := info.tt.Get(key)
	t.Logf("X=%s Y=%s d=%d static=%d score=%d calls=%v starts=%d quiets=%d noisy=%d store=%v/%s/%d/d%d/bound%d", xs, ys, d, s.fr(ply).staticEval, score, calls, info.LegalChildren, p.nQuiets, p.nNoisy, hit, stored.ToString(), z, depth, bound)
	on := v2BundlePrune != 0
	if us != "" {
		winner := x
		if on {
			winner = y
		}
		if p.nQuiets != 2 || p.quiets[0] != tt || p.quiets[1] != winner || stored != winner || info.LegalChildren != 2 {
			t.Fatal("membership")
		}
		if on && int(*my) != map[int]int{4: 1125, 8: 338}[bit] {
			t.Fatal("winner", *my)
		}
	} else {
		loop := on != (bit == 256)
		if (p.nQuiets == 2) != loop || loop && (p.quiets[0] != y || p.quiets[1] != x || *mx <= 0 || *my >= 100) || !loop && (*mx != 0 || *my != 100) {
			t.Fatal("feedback")
		}
		if bit == 16 && !on && score != 80 || bit == 32 && nullDepth != b2i(on) {
			t.Fatal("early gate")
		}
		if bit >= 64 {
			want := -1
			if !loop || bit == 512 {
				want = 1 + b2i(bit == 512 && !on)
			}
			if confirm != want || !loop && (!hit || !stored.IsCapture() || int(depth) != confirm+1 || bound != LowerBound || score != 193) {
				t.Fatal("confirmation", confirm, want)
			}
		}
	}
	bundleUnwound(t, s, pos, info, snap, rep)
	return before, after
}

func TestV2PruneOrder(t *testing.T) {
	for _, a := range []int{0, 255} {
		for bit := 1; bit <= 512; bit *= 2 {
			t.Run(fmt.Sprintf("A%d/B%d", a, bit), func(t *testing.T) {
				setSearchOptionForTest(t, &v2BundleHistory, a)
				setSearchOptionForTest(t, &v2BundlePrune, 0)
				var initial [2]pruneRank
				var xFirst bool
				for _, b := range []int{0, bit} {
					v2BundlePrune = b
					run := pruneOrdinary
					if bit < 4 {
						run = prunePrevious
					}
					before, after := run(t, bit)
					t.Logf("A=%d B=%d [rank key H S M] X,Y before=%v after=%v", a, b, before, after)
					first := after[0].rank < after[1].rank
					if b == 0 {
						initial, xFirst = before, first
					} else if initial != before || xFirst == first {
						t.Fatal("not an inversion on common inputs")
					}
				}
			})
		}
	}
}

func TestV2PrunePlan(t *testing.T) {
	setSearchOptionForTest(t, &v2BundlePrune, 0)
	pos, info, s := pruneState(t, pruneTake, 7, -20)
	m := adapterLegalMove(t, pos, "c4d5")
	key := s.key(pos.Hash(), pos.HalfMoveClock)
	snap, rep := snapshotPVPosition(pos), info.RepStackLen
	for d := 3; d <= 7; d++ {
		for i := 0; i <= 1; i++ {
			for mask := 0; mask < 16; mask++ {
				v2BundlePrune = mask << 6
				target := 236 - 43*i
				c := max(1, d-4-i*b2i(mask&8 != 0))
				for _, cut := range []bool{true, false} {
					want := (d >= 5 || d == 4 && i == 1 && cut && mask&4 != 0) && (mask&1 == 0 || cut)
					plan, ok := v2PlanProbCut(d, 0, 300, i != 0, cut, 0, false, 0, 0)
					if ok != want || ok && (plan.target != target || plan.confirm != c || plan.store != c+1 || plan.threshold != (target-300)*b2i(mask&2 == 0)) {
						t.Fatal(d, i, mask, cut, plan)
					}
					info.tt.Clear()
					s.prepare(info)
					s.fr(4).staticEval = -20 - i
					prunePrime(t, s, pos, info, m, target)
					calls := 0
					s.searchObserver = func(at, h, a, b int) {
						if at == 6 || info.Stopped {
							return
						}
						if at != 7 || h != c || a != -target || b != 1-target || s.fr(7).move != m {
							t.Fatal("confirmation", d, i, mask, h, a, b)
						}
						calls++
						info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), 0, int16(-target-7), 8, Exact, false)
					}
					// Stop at the ordinary loop so it cannot imitate a PC store.
					s.moveLoopObserver = func(int) { info.Stopped = true }
					starts := info.LegalChildren
					v := s.search(pos, info, d, 6, -1, 0, cut)
					stored, score, h, bound, hit, pv := info.tt.Get(key)
					if calls != b2i(want) || hit != want || want && (v != target+7 || int(score) != v || stored != m || int(h) != c+1 || bound != LowerBound || pv || info.LegalChildren != starts+1) {
						t.Fatal("store", d, i, mask, cut, v, calls, hit, h)
					}
					info.Stopped = false
					bundleUnwound(t, s, pos, info, snap, rep)
				}
			}
		}
	}
	// An encoded quiet can veto even if it would fail pseudo-legality.
	v2BundlePrune = 64
	for _, tc := range []struct {
		move Move
		open bool
	}{
		{0, true}, {m, true}, {NewMove(E5, D6, WhitePawn, BlackPawn, NoType, EnPassant|Capture), true},
		{NewMove(A7, A8, WhitePawn, 0, Queen, 0), true}, {NewMove(A7, A8, WhitePawn, 0, Knight, 0), true},
		{NewMove(E1, G1, WhiteKing, 0, NoType, KingSideCastle), false}, {NewMove(G1, G5, WhiteKnight, 0, NoType, 0), false}, {adapterLegalMove(t, pos, "g1f3"), false},
	} {
		if _, ok := v2PlanProbCut(5, 0, 0, true, true, tc.move, true, 1, -20); ok != tc.open {
			t.Fatal(tc)
		}
	}
	for _, mask := range []int{0, 256, 512, 768} {
		v2BundlePrune = mask
		for _, bound := range []NodeType{LowerBound, UpperBound, Exact} {
			for _, test := range []struct{ d, z int }{{1, 192}, {2, 192}, {2, 193}} {
				info.tt.Clear()
				s.prepare(info)
				info.tt.Set(key, EmptyMove, int16(test.z), int8(test.d), bound, false)
				s.fr(4).staticEval = -21
				s.pickers[0].moves[0] = 0
				want := mask&512 == 0 || test.d < 2 || test.z == 193
				// A lower or exact score of 193 would otherwise change E and allow null.
				s.nmpMinPly = 7
				prunePrime(t, s, pos, info, m, 193)
				s.searchObserver = func(at, h, a, b int) {
					if at == 7 && a == -193 {
						info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), 0, -193, 5, Exact, false)
					}
				}
				s.moveLoopObserver = func(int) {
					if !want && s.pickers[0].moves[0] != 0 {
						t.Fatal("generated despite veto")
					}
					info.Stopped = true
				}
				v := s.search(pos, info, 6, 6, -1, 0, true)
				if (v == 193) != want {
					t.Fatal(mask, bound, test, v)
				}
				info.Stopped = false
			}
		}
	}
	v2BundlePrune = 256
	setSearchOptionForTest(t, &v2PCDepth, 6)
	if _, ok := v2PlanProbCut(4, 0, 0, true, true, 0, false, 0, 0); ok {
		t.Fatal("configured minimum")
	}
}

func TestV2PruneProbeStop(t *testing.T) {
	for _, stage := range []string{"start", "q", "confirm", "legacy", "below", "miss", "hit", "refused"} {
		t.Run(stage, func(t *testing.T) {
			setSearchOptionForTest(t, &NodeCountOnce, b2i(stage == "start"))
			setSearchOptionForTest(t, &v2BundlePrune, 1023)
			pos, info, s := pruneState(t, pruneTake, 4, 0)
			snap, rep := snapshotPVPosition(pos), info.RepStackLen
			m := adapterLegalMove(t, pos, "c4d5")
			key := s.key(pos.Hash(), pos.HalfMoveClock)
			plan, ok := v2PlanProbCut(4, -300, 0, true, true, 0, false, 0, 0)
			if !ok || plan.target != -107 {
				t.Fatal(plan)
			}
			prunePrime(t, s, pos, info, m, -107-b2i(stage == "below"))
			if stage == "refused" {
				info.tt.Set(key, 0, 88, 12, Exact, false)
			}
			switch stage {
			case "start":
				info.Nodes, info.maxNodes = 1, 1
			case "q":
				info.maxNodes = 1
			case "legacy":
				info.maxNodes = 2
			}
			called := false
			s.searchObserver = func(at, h, a, b int) {
				if at != 7 || h != 1 || a != 107 || b != 108 || called {
					t.Fatal("request")
				}
				called = true
				if stage == "confirm" {
					info.Stopped = true
				}
				info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), 0, int16(100+8*b2i(stage == "miss")), 4, Exact, false)
			}
			f := s.fr(6)
			f.ttPv = true
			s.top = 1
			v, ok := s.runProbCut(pos, info, f, &s.pickers[0], key, 4, 6, plan, true)
			s.top--
			stored, score, d, bound, hit, pv := info.tt.Get(key)
			want := stage == "hit" || stage == "refused"
			if ok != want || hit != want || want && v != -100 || stage == "hit" && (stored != m || score != -100 || d != 2 || bound != LowerBound || !pv) || stage == "refused" && d != 12 {
				t.Fatal(stage, ok, hit, v, score, d)
			}
			if called != (stage != "start" && stage != "q" && stage != "below") || info.Stopped != (!want && stage != "miss" && stage != "below") || info.LegalChildren != uint64(b2i(stage != "start")) || s.pickers[0].nNoisy != 0 {
				t.Fatal("accounting", called, info.Stopped, info.LegalChildren)
			}
			bundleUnwound(t, s, pos, info, snap, rep)
		})
	}
}

func TestV2PruneCapture(t *testing.T) {
	for _, tc := range []struct {
		fen, uci string
		gain     int
	}{
		{"4k3/8/8/3pP3/8/8/8/4K3 w - d6 0 20", "e5d6", 100},
		{"k3r3/8/8/3pP3/8/8/8/4K3 w - d6 0 20", "", 0},
		{"4k3/P7/8/8/8/8/7p/4K3 w - - 0 45", "", 0},
		{"1r2k3/P7/8/8/8/8/6p1/4K3 w - - 0 45", "a7b8q", 1350},
		{"4k3/6P1/8/8/8/8/p7/1R2K3 b - - 0 45", "a2b1q", 1350},
		{pruneTake, "c4d5", 500},
	} {
		pos, info, s := pruneState(t, tc.fen, 5, 0)
		snap, rep := snapshotPVPosition(pos), info.RepStackLen
		key := s.key(pos.Hash(), pos.HalfMoveClock)
		for _, delta := range []int{0, 1} {
			info.tt.Clear()
			var m Move
			if tc.uci != "" {
				m = adapterLegalMove(t, pos, tc.uci)
				prunePrime(t, s, pos, info, m, 193)
			}
			plan := v2PCPlan{193, tc.gain + delta, 1, 2}
			s.searchObserver = func(at, h, a, b int) {
				if s.fr(at).move != m {
					t.Fatal("wrong capture")
				}
				info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), 0, -193, 5, Exact, false)
			}
			s.top = 1
			_, ok := s.runProbCut(pos, info, s.fr(6), &s.pickers[0], key, 5, 6, plan, true)
			s.top--
			if ok != (tc.uci != "" && delta == 0) {
				t.Fatal(tc, delta, ok, v2ProbCutCaptureBound(pos))
			}
			bundleUnwound(t, s, pos, info, snap, rep)
		}
	}
}

func TestV2PruneNull(t *testing.T) {
	for _, mask := range []int{0, 32, 1023} {
		for _, stage := range []string{"shallow", "lock", "stopNull", "stopVerify", "success", "failure", "floor", "below", "parent", "ahead", "clock98", "clock99"} {
			t.Run(fmt.Sprintf("%d/%s", mask, stage), func(t *testing.T) {
				setSearchOptionForTest(t, &v2BundlePrune, mask)
				d, raw, lock, clock := 14, 193, 0, 0
				switch stage {
				case "shallow":
					d = 13
				case "lock":
					lock = 3
				case "ahead":
					lock = 7
				case "floor":
					d, raw = 4, 63
				case "below":
					d, raw = 4, 62
				case "clock98":
					clock = 98
				case "clock99":
					clock = 99
				}
				pos, info, s := pruneState(t, fmt.Sprintf("4k3/8/8/3pP3/8/8/8/4K1N1 w - d6 %d 20", clock), d, raw)
				snap, rep := snapshotPVPosition(pos), info.RepStackLen
				s.nmpMinPly = lock
				s.fr(6).isNull = stage == "parent"
				s.fr(4).staticEval = raw
				info.cuckooStart = 2
				null, verify, loop := false, false, false
				h := d - 4 - d/3 - raw/193 + b2i(mask != 0)
				s.searchObserver = func(at, depth, a, b int) {
					if s.top == 0 {
						return
					}
					if at == 7 && s.fr(at).isNull {
						null = true
						if depth != h || a != 0 || b != 1 || info.evaluator.evaluationDepth() != 1 {
							t.Fatal("null", depth, h)
						}
						if stage == "stopNull" || clock != 0 {
							info.Stopped = true
							return
						}
						info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), 0, -17, 20, Exact, false)
					} else if at == 6 {
						verify = true
						if s.nmpMinPly != 6+h*11/16 || depth != h || info.RepStackLen != rep || a != -1 || b != 0 {
							t.Fatal("verification", depth, h, s.nmpMinPly)
						}
						if stage == "stopVerify" {
							info.Stopped = true
							return
						}
						z := 9
						if stage == "failure" {
							z = -1
						}
						info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), 0, int16(z), 20, Exact, false)
					}
				}
				s.moveLoopObserver = func(at int) { loop = true; info.Stopped = true }
				v := s.search(pos, info, d, 6, -1, 0, true)
				admitted := stage != "below" && stage != "ahead" && stage != "parent"
				if null != admitted || verify != (admitted && d >= 14 && lock == 0 && stage != "stopNull" && clock == 0) || loop != (!admitted || stage == "failure") || !info.Stopped && v != 17 {
					t.Fatal(null, verify, loop, v)
				}
				if s.nmpMinPly != lock || info.cuckooStart != 2 || s.fr(7).isNull {
					t.Fatal("null unwind")
				}
				bundleUnwound(t, s, pos, info, snap, rep)
			})
		}
	}
}

func TestV2PruneFeedback(t *testing.T) {
	setSearchOptionForTest(t, &v2BundlePrune, 1023)
	setSearchOptionForTest(t, &v2BundleHistory, 0)
	s := new(v2State)
	pos := bundlePosition(t, s)
	x, y, z := adapterLegalMove(t, pos, "g1f3"), adapterLegalMove(t, pos, "b1c3"), adapterLegalMove(t, pos, "e2e3")
	for _, a := range []int{0, 255} {
		v2BundleHistory = a
		for _, n := range []int{1, 2} {
			s.hist.clear()
			p := v2Picker{quiets: [64]Move{x, y, z}, nQuiets: n + 1}
			p.quiets[n] = z
			s.fr(6).moveCount = n + 1
			s.updateNodeHistories(pos, &p, 6, 4, -1, 0, 0, z, 0, false, false)
			u, v := -836, -836
			if a != 0 && n == 2 {
				u, v = -820, -728
			}
			if int(*bundleCells(s, pos, x)[0]) != u || int(*bundleCells(s, pos, y)[0]) != v*b2i(n == 2) || *bundleCells(s, pos, z)[0] != 721 {
				t.Fatal(a, n)
			}
		}
	}
}

func TestV2PruneRecovery(t *testing.T) {
	for _, mode := range []string{"legacy", "rescue", "double", "lmp", "futile", "continuation", "predicted"} {
		t.Run(mode, func(t *testing.T) {
			setSearchOptionForTest(t, &v2BundlePrune, 4*b2i(mode != "legacy"))
			pos, info, s := pruneState(t, pruneStart, 2, 0)
			x := adapterLegalMove(t, pos, "g1f3")
			u := adapterLegalMove(t, pos, "e2e3")
			if mode == "double" {
				u = adapterLegalMove(t, pos, "e2e4")
				if moveIsPseudoLegal(pos, u) {
					t.Fatal("expected deferred double push")
				}
			}
			for _, m := range GenerateLegalMoves(pos) {
				*s.mainEntryDirect(pos, White, m) = -16384
			}
			*s.mainEntryDirect(pos, White, u) = 16000
			*s.mainEntryDirect(pos, White, x) = 0
			s.hist.pawn[s.pawnBucket(pos)][WhiteKnight][F3] = -15202
			info.tt.Set(s.key(pos.Hash(), 0), u, 0, 1, LowerBound, false)
			beta := 0
			switch mode {
			case "lmp":
				setSearchOptionForTest(t, &v2LMPBase, 1)
				setSearchOptionForTest(t, &v2LMPQuad, 0)
			case "futile":
				beta = 70
			case "continuation":
				setSearchOptionForTest(t, &v2ContHistPrune, 1)
				for _, other := range GenerateLegalMoves(pos) {
					s.hist.pawn[s.pawnBucket(pos)][other.MovingPiece()][other.Destination()] = -15202
				}
			case "predicted":
				setSearchOptionForTest(t, &v2HistPruneLMR, 1)
			}
			s.searchObserver = func(at, d, a, b int) {
				if at != 7 {
					return
				}
				m := s.fr(at).move
				if m != u && m != x {
					t.Fatal("unexpected start", m)
				}
				info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), 0, int16(b2i(m == u)-beta), 8, Exact, false)
			}
			score := s.search(pos, info, 2, 6, beta-1, beta, false)
			p := &s.pickers[0]
			want := mode == "rescue" || mode == "double"
			if p.nQuiets != 1+b2i(want) || p.quiets[0] != u || want && p.quiets[1] != x || (score >= beta) != want {
				t.Fatal(mode, score, p.nQuiets)
			}
			if v2FutilityMargin(0, -7601, 0) != 69 {
				t.Fatal("signed margin")
			}
		})
	}
}

func TestV2PruneClose(t *testing.T) {
	setSearchOptionForTest(t, &v2BundlePrune, 3)
	setSearchOptionForTest(t, &v2BundleHistory, 255)
	for _, tc := range []struct{ static, beta, z, score, step int }{
		{50, 49, 49, 49, 0}, {50, 50, 50, 50, 0}, {50, 51, 51, 51, 1},
		{50, 50, 49, 49, -1}, {50, 51, 50, 50, 0}, {50, 52, 51, 51, 0},
		{150, 100, 201, 175, 25}, {175, 100, 201, 175, 0},
	} {
		t.Run(fmt.Sprint(tc), func(t *testing.T) {
			pos, info, s := pruneState(t, pruneStart, 4, tc.static)
			bundlePosition(t, s)
			m := s.corrMoves(6)
			x := adapterLegalMove(t, pos, "e2e3")
			info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), x, 0, 1, LowerBound, false)
			s.searchObserver = func(at, d, a, b int) {
				if at == 7 {
					info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), 0, int16(-tc.z), 9, Exact, false)
				}
			}
			score := s.search(pos, info, 4, 6, tc.beta-1, tc.beta, false)
			k := v2CorrKeysOf(&pos.Board)
			if score != tc.score || int(s.corr.pawn[White][k.pawn]) != tc.step {
				t.Fatal(score, s.corr.pawn[White][k.pawn])
			}
			if tc.step != 0 && (s.corr.contPair == nil || int(*s.corr.pair(White, m.second, m.latest)) != tc.step || int(*s.corr.pair(White, m.fourth, m.latest)) != tc.step/2) {
				t.Fatal("pair residual")
			}
			if tc.step == 0 && s.corr.contPair != nil {
				t.Fatal("bound should skip")
			}
			if tc.z == 201 && *s.mainEntryDirect(pos, White, x) != 911 {
				t.Fatal("pre-blend bonus")
			}
		})
	}
}

// Exercise the same early returns, retry stops, and per-ply restoration
// assertions with both policies enabled.
func TestV2PruneCross(t *testing.T) {
	setSearchOptionForTest(t, &v2BundlePrune, 1023)
	for _, tc := range []struct {
		name string
		run  func(*testing.T)
	}{
		{"aliases", TestV2BundleAliases}, {"lists", TestV2BundleLimits}, {"TT", TestV2BundleTT},
		{"retry", TestV2BundleRetryAndStop}, {"singular", TestV2BundleSingular},
		{"special", TestV2BundleSpecialMoves}, {"restricted", TestV2BundleRestrictedAndInterrupted}, {"capture", TestV2BundleStoppedCapture},
		{"safe", TestV2QuietSEESafeSquares}, {"samePly", TestV2QuietSEESafeSquaresExcludedReentry},
		{"continuation", TestV2ContinuationHistoryPruning}, {"predicted", TestV2HistPruneLMR},
	} {
		t.Run(tc.name, tc.run)
	}
}

func TestV2PruneGates(t *testing.T) {
	for _, tc := range []struct {
		name              string
		d, raw, ref, beta int
		cut               bool
	}{
		{"tie", 4, 190, 190, 0, true}, {"shallowTT", 4, 190, 190, 0, false}, {"deep", 9, 500, 500, 0, true}, {"depthLimit", 10, 600, 600, 0, false},
		{"quietTT", 4, 190, 190, 0, false}, {"ttPV", 4, 190, 190, 0, false}, {"noPawnPiece", 6, 20, 20, 0, false}, {"mate", 6, 20, 20, -MATE_IN_MAX, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setSearchOptionForTest(t, &v2BundlePrune, 1023)
			fen := pruneStart
			if tc.name == "noPawnPiece" {
				fen = "4k3/8/8/1p4p1/2P2P2/8/8/4K3 w - - 0 1"
			}
			if tc.name == "mate" {
				setSearchOptionForTest(t, &v2RFPDepth, 0)
			}
			pos, info, s := pruneState(t, fen, tc.d, tc.raw)
			s.fr(4).staticEval = tc.ref
			key := s.key(pos.Hash(), pos.HalfMoveClock)
			switch tc.name {
			case "quietTT":
				info.tt.Set(key, adapterLegalMove(t, pos, "e2e3"), 0, 1, LowerBound, false)
			case "ttPV":
				info.tt.Set(key, 0, 0, 1, LowerBound, true)
			case "shallowTT":
				info.tt.Set(key, 0, 180, 1, UpperBound, false)
			}
			loop := false
			s.moveLoopObserver = func(at int) { loop = true; info.Stopped = true }
			s.searchObserver = func(at, d, a, b int) {
				if at == 7 && s.fr(7).isNull {
					t.Fatal("ineligible null")
				}
			}
			v := s.search(pos, info, tc.d, 6, tc.beta-1, tc.beta, tc.name == "mate" || tc.name == "noPawnPiece")
			if loop == tc.cut || tc.cut && v != tc.raw/2 || s.fr(6).staticEval != tc.raw {
				t.Fatal(loop, v, s.fr(6).staticEval)
			}
		})
	}
}

// A PV raise after generation changes the live history threshold. A
// deferred TT double push prevents IIR while still generating the list first.
func TestV2PruneLiveDepth(t *testing.T) {
	setSearchOptionForTest(t, &v2BundlePrune, 4)
	pos, info, s := pruneState(t, pruneStart, 5, 0)
	first, x, y := adapterLegalMove(t, pos, "e2e4"), adapterLegalMove(t, pos, "g1f3"), adapterLegalMove(t, pos, "b1c3")
	key := s.key(pos.Hash(), 0)
	info.tt.Set(key, first, 0, 5, UpperBound, false)
	*s.mainEntryDirect(pos, White, first) = 16000
	*s.mainEntryDirect(pos, White, x) = -10241
	*s.mainEntryDirect(pos, White, y) = 100
	s.fr(3).cont = new(v2ContTable)
	s.fr(3).cont[WhiteKnight][F3] = 16384
	s.hist.pawn[s.pawnBucket(pos)][WhiteKnight][F3] = 8192
	var order []Move
	s.searchObserver = func(at, h, a, b int) {
		if at != 7 {
			return
		}
		if len(order) == 0 && (h != 4 || s.pickers[0].stage != v2StageQuiet || s.pickers[0].idx == 0) {
			t.Fatal("expected generated first PV child at d4", h)
		}
		if len(order) == 1 && a != -1 {
			t.Fatal("first move did not raise alpha to zero", a)
		}
		order = append(order, s.fr(at).move)
		if len(order) > 1 {
			info.Stopped = true
		}
	}
	s.search(pos, info, 5, 6, -100, 100, false)
	if len(order) != 2 || order[0] != first || order[1] != y {
		t.Fatal("live d4", order)
	}
}

func TestV2PruneTrainingScope(t *testing.T) {
	setSearchOptionForTest(t, &v2BundlePrune, 3)
	for _, mode := range []string{"pvLow", "pvHigh", "pvTie", "selected", "excluded", "early", "capture", "decisive", "check", "q"} {
		t.Run(mode, func(t *testing.T) {
			fen := pruneStart
			if mode == "capture" {
				fen = pruneTake
			}
			if mode == "check" {
				fen = "4r1k1/5ppp/8/8/8/8/3B1PPP/4K3 w - - 1 31"
			}
			pos, info, s := pruneState(t, fen, 2, 0)
			bundlePosition(t, s)
			k := v2CorrKeysOf(&pos.Board)
			key := s.key(pos.Hash(), pos.HalfMoveClock)
			raw := 20
			if mode == "pvLow" {
				raw = -20
			}
			if mode == "pvTie" {
				raw = 0
			}
			s.evalCache[key&(1<<v2EvalCacheBits-1)] = v2EvalEntry{key: key, eval: int32(raw)}
			ply := 6
			a, b := -100, 100
			switch mode {
			case "selected":
				ply = 0
				s.rootSelection = &v2RootSelection{moves: GenerateLegalMoves(pos)[:1]}
			case "excluded":
				s.fr(ply).excluded = adapterLegalMove(t, pos, "g1f3")
				s.fr(ply).staticEval = 42
			case "early":
				a, b = -1, 0
				info.tt.Set(key, 0, 5, 4, Exact, false)
			case "capture", "decisive":
				a, b = -1, 0
				s.searchObserver = func(at, d, x, y int) {
					if at == ply+1 {
						v := 10
						if mode == "decisive" {
							v = MATE_VALUE - 20
						}
						info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), 0, info.v2ScoreToTT(-v, at), 4, Exact, false)
					}
				}
			}
			if mode == "q" {
				s.qsearch(pos, info, ply, a, b)
			} else {
				s.search(pos, info, 2, ply, a, b, false)
			}
			if mode == "excluded" && s.fr(ply).staticEval != 42 {
				t.Fatal("exclusion reread")
			}
			if mode == "check" && s.fr(ply).staticEval != v2NoEval {
				t.Fatal("in-check static")
			}
			if mode == "capture" {
				m, _, _, _, _, _ := info.tt.Get(key)
				if !m.IsCapture() {
					t.Fatal("expected noisy winner")
				}
			}
			if strings.HasPrefix(mode, "pv") {
				_, z, storedDepth, bound, hit, _ := info.tt.Get(key)
				if !hit || bound != Exact || z != 0 || int(s.corr.pawn[White][k.pawn]) != -raw*int(storedDepth)/4 {
					t.Fatal("exact correction", z, bound, s.corr.pawn[White][k.pawn])
				}
			} else if s.corr.pawn[White][k.pawn] != 0 {
				t.Fatal("unexpected parent training")
			}
		})
	}
}
