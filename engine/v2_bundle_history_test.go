package engine

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// An interior node, with real continuation keys for each preceding move.
func bundlePosition(t *testing.T, s *v2State) *Position {
	t.Helper()
	pos := newUCIStartingPosition()
	for i, uci := range []string{"a2a3", "a7a6", "h2h3", "h7h6", "b2b3", "b7b6"} {
		m := adapterLegalMove(t, pos, uci)
		if _, _, _, ok := pos.MakeMove(m); !ok {
			t.Fatal(uci)
		}
		f := s.fr(i + 1)
		f.move, f.cont = m, s.hist.continuation(m, pos.IsInCheck())
	}
	return pos
}

// In order: main, reply, second, fourth, pawn, sixth.
func bundleCells(s *v2State, pos *Position, m Move) [6]*int16 {
	pc, to := m.MovingPiece(), m.Destination()
	return [6]*int16{s.mainEntryDirect(pos, pos.Turn(), m), &s.contAt(6, 1)[pc][to], &s.contAt(6, 2)[pc][to],
		&s.contAt(6, 4)[pc][to], &s.hist.pawn[s.pawnBucket(pos)][pc][to], &s.contAt(6, 6)[pc][to]}
}

type bundlePick struct {
	move         Move
	key, history int32
}

func bundleOrder(s *v2State, pos *Position, ply int, tt Move, afterFirst func()) []bundlePick {
	var p v2Picker
	s.pickerInit(&p, s.fr(ply), tt)
	var order []bundlePick
	for {
		m := s.next(&p, pos, ply, false, nil, 4, 0)
		if m == EmptyMove {
			return order
		}
		item := bundlePick{move: m}
		if m != tt && p.stage != v2StageBadNoisy {
			item.key = p.scores[p.idx-1]
			if v2Quiet(m) {
				item.history = p.hscore[p.idx-1]
			}
		}
		order = append(order, item)
		if len(order) == 1 && afterFirst != nil {
			afterFirst()
		}
	}
}

func bundlePrefix(t *testing.T, order []bundlePick, moves ...Move) {
	t.Helper()
	var trace []string
	for i, p := range order {
		trace = append(trace, fmt.Sprintf("%d:%s/%d/%d", i+1, p.move.ToString(), p.key, p.history))
	}
	t.Logf("mask=%d yield:move/key/H %s", v2BundleHistory, strings.Join(trace, " "))
	if len(order) < len(moves) {
		t.Fatal("incomplete picker")
	}
	for i, m := range moves {
		if order[i].move != m {
			t.Fatalf("rank %d want %s", i+1, m.ToString())
		}
	}
}

func TestV2BundleOrder(t *testing.T) {
	setSearchOptionForTest(t, &v2BundleHistory, 0)
	for _, tc := range []struct {
		bit    int
		seed   [6]int16
		h, key int32
	}{
		{1, [6]int16{600, 0, -400}, 200, 500},
		{2, [6]int16{0, 600, -400}, 200, 500},
		{4, [6]int16{4: 601}, 300, 601},
		{8, [6]int16{3: 603}, 301, 452},
		{16, [6]int16{2: 1, 5: 2004}, 1, 502},
	} {
		for _, mask := range []int{0, tc.bit} {
			v2BundleHistory = mask
			s := new(v2State)
			pos := bundlePosition(t, s)
			x, y := adapterLegalMove(t, pos, "g1f3"), adapterLegalMove(t, pos, "b1c3")
			for i, c := range bundleCells(s, pos, x) {
				*c = tc.seed[i]
			}
			*bundleCells(s, pos, y)[2] = 400
			order := bundleOrder(s, pos, 6, EmptyMove, nil)
			a, b, key := 0, 1, tc.key
			if mask == 0 {
				a, b, key = 1, 0, tc.h
			}
			bundlePrefix(t, order, []Move{x, y}[a], []Move{x, y}[b])
			if order[a] != (bundlePick{x, key, tc.h}) || order[b] != (bundlePick{y, 400, 400}) {
				t.Fatal("wrong key or detached history")
			}
			// Independently reconstruct the pristine strict-first-maximum tie permutation.
			var buf [256]Move
			n := generateQuietsIntoBuffer(pos, buf[:])
			for i := 0; i < 2; i++ {
				j := slices.Index(buf[i:n], order[i].move) + i
				buf[i], buf[j] = buf[j], buf[i]
			}
			if len(order) != n {
				t.Fatal("quiet count")
			}
			for i := range order {
				if order[i].move != buf[i] {
					t.Fatal("tie permutation")
				}
			}
			var p v2Picker
			s.pickerInit(&p, s.fr(6), EmptyMove)
			first := s.next(&p, pos, 6, false, nil, 4, 0)
			if s.firstMoveStat(&p, pos, first, 6) != order[0].history {
				t.Fatal("first stat")
			}
			other := order[1].move
			poisoned := bundleOrder(s, pos, 6, EmptyMove, func() {
				for _, pick := range order[1:] {
					*s.mainEntryDirect(pos, White, pick.move) = -12345
				}
			})
			if !slices.Equal(poisoned, order) || slices.Equal(bundleOrder(s, pos, 6, EmptyMove, nil), order) {
				t.Fatal("cache lifetime")
			}
			if s.next(&p, pos, 6, false, nil, 4, 0) != other || p.hscore[p.idx-1] != order[1].history {
				t.Fatal("later stat")
			}
		}
	}
}

func TestV2BundleSignedScores(t *testing.T) {
	setSearchOptionForTest(t, &v2BundleHistory, 0)
	s := new(v2State)
	pos := bundlePosition(t, s)
	x := adapterLegalMove(t, pos, "g1f3")
	check := func(mask int, seed [6]int16, h, key int) {
		t.Helper()
		v2BundleHistory = mask
		s.hist.clear()
		for i, c := range bundleCells(s, pos, x) {
			*c = seed[i]
		}
		for _, p := range bundleOrder(s, pos, 6, EmptyMove, nil) {
			if p.move == x {
				if int(p.history) != h || int(p.key) != key {
					t.Fatalf("mask %d seed %v H/key %d/%d want %d/%d", mask, seed, p.history, p.key, h, key)
				}
				return
			}
		}
		t.Fatal("missing knight")
	}
	for mask := 0; mask < 256; mask++ {
		key := -1108
		for i, d := range []int{-301, 50, -301, -151, -501} {
			if mask&(1<<i) != 0 {
				key += d
			}
		}
		check(mask, [6]int16{-603, 101, -5, -603, -601, -2007}, -1108, key)
	}
	for _, sign := range []int{1, -1} {
		n := int16(sign * 16384)
		check(255, [6]int16{n, n, n, n, n, n}, sign*65536, sign*98304)
		for i, h := range []int{1, 1, 1, 0, 0, 0} {
			var seed [6]int16
			seed[i] = int16(sign)
			check(255, seed, h*sign, (h+b2i(i == 4))*sign)
		}
	}
	setSearchOptionForTest(t, &v2ContWeight4, 17)
	setSearchOptionForTest(t, &v2ContWeight6, 512)
	check(24, [6]int16{3: 603, 5: 2004}, 1012, 1454)
	var p v2Picker
	s.updateQuietWithPolicy(&p, pos, 6, x, 721, 24)
	if got := *bundleCells(s, pos, x)[5]; got != 2004+721-2004*721/16384 {
		t.Fatal("legacy sixth double trained", got)
	}
}

func TestV2BundleOrdinary(t *testing.T) {
	setSearchOptionForTest(t, &v2BundleHistory, 0)
	for _, mask := range []int{0, 8, 16, 24, 255} {
		v2BundleHistory = mask
		s := new(v2State)
		pos := bundlePosition(t, s)
		x, y := adapterLegalMove(t, pos, "g1f3"), adapterLegalMove(t, pos, "b1c3")
		p := v2Picker{nQuiets: 2, quiets: [64]Move{y, x}}
		s.fr(6).moveCount = 2
		s.updateNodeHistories(pos, &p, 6, 4, -100, 0, 0, x, EmptyMove, true, false)
		for m, step := range map[Move]int{x: 721, y: -836} {
			four, six := step/2, 0
			if mask&8 != 0 {
				four = step * 3 / 4
			}
			if mask&16 != 0 {
				six = step / 4
			}
			var got [6]int
			for i, c := range bundleCells(s, pos, m) {
				got[i] = int(*c)
			}
			t.Logf("mask=%d %s M K1 K2 K4 W K6 %v", mask, m.ToString(), got)
			if got != [6]int{step, step, step, four, step, six} {
				t.Fatal(got)
			}
		}
	}
}

func TestV2BundleReread(t *testing.T) {
	setSearchOptionForTest(t, &v2BundleHistory, 0)
	for _, tc := range []struct {
		mask          int
		z, main, pawn int16
		h             int32
	}{
		{0, -836, 1062, -836, 644}, {32, -820, 1080, -820, 670}, {64, -836, 1167, -743, 796}, {96, -820, 1184, -728, 820},
	} {
		// Double pushes are deferred to generation by moveIsPseudoLegal.
		// Repeat the same feedback with single pushes to exercise TT-first.
		for _, pushes := range [][2]string{{"e2e4", "d2d4"}, {"e2e3", "d2d3"}} {
			v2BundleHistory = tc.mask
			s, pos := new(v2State), newUCIStartingPosition()
			x, y := adapterLegalMove(t, pos, "g1f3"), adapterLegalMove(t, pos, "b1c3")
			z, w := adapterLegalMove(t, pos, pushes[0]), adapterLegalMove(t, pos, pushes[1])
			main := func(m Move) *int16 { return s.mainEntryDirect(pos, White, m) }
			*main(x), *main(y), *main(w) = 2000, 657, 1000
			pre := bundleOrder(s, pos, 0, z, nil)
			if pushes[0] == "e2e4" {
				bundlePrefix(t, pre, x, w, y)
			} else {
				bundlePrefix(t, pre, z, x, w, y)
			}
			p := v2Picker{nQuiets: 3, quiets: [64]Move{z, x, w}}
			s.fr(0).moveCount = 3
			s.updateNodeHistories(pos, &p, 0, 4, -100, 0, 0, w, z, true, false)
			post := bundleOrder(s, pos, 0, w, nil)
			if tc.mask == 0 {
				bundlePrefix(t, post, w, y, x)
			} else {
				bundlePrefix(t, post, w, x, y)
			}
			if *main(z) != tc.z || *main(x) != tc.main || s.hist.pawn[s.pawnBucket(pos)][WhiteKnight][F3] != tc.pawn ||
				!slices.Contains(post, bundlePick{x, tc.h, tc.h}) || !slices.Contains(post, bundlePick{y, 657, 657}) {
				t.Fatal("quiet feedback")
			}
		}
	}
	for _, mask := range []int{0, 128} {
		v2BundleHistory = mask
		s := new(v2State)
		pos := n3cPosition(t, "4k3/8/8/1p4p1/2P2P2/8/8/4K3 w - - 0 1")
		x, y := adapterLegalMove(t, pos, "c4b5"), adapterLegalMove(t, pos, "f4g5")
		s.hist.capture[WhitePawn][B5][Pawn] = 1000
		s.hist.capture[WhitePawn][G5][Pawn] = -690
		pre := bundleOrder(s, pos, 0, EmptyMove, nil)
		bundlePrefix(t, pre, x, y)
		if pre[0].key != 1700 || pre[1].key != 10 {
			t.Fatal("capture seed")
		}
		p := v2Picker{nNoisy: 2, noisy: [32]Move{x, y}}
		s.fr(0).moveCount = 2
		s.updateNodeHistories(pos, &p, 0, 4, -100, 0, 0, y, EmptyMove, true, false)
		post := bundleOrder(s, pos, 0, EmptyMove, nil)
		if mask == 0 {
			bundlePrefix(t, post, x, y)
		} else {
			bundlePrefix(t, post, y, x)
		}
		if s.captHist(y) != 61 || s.captHist(x) != 113-b2i(mask != 0)*150 || !slices.Contains(post, bundlePick{y, 761, 0}) ||
			!slices.Contains(post, bundlePick{x, int32(700 + s.captHist(x)), 0}) {
			t.Fatal("capture feedback")
		}
	}
}

func TestV2BundleReset(t *testing.T) {
	setSearchOptionForTest(t, &v2BundleHistory, 0)
	t.Setenv("NGN_TUNABLES", "1")
	u := NewUCIEngine()
	var out bytes.Buffer
	u.handleCommand("uci", &out)
	if strings.Count(out.String(), "option name V2_BundleHistory type spin default 0 min 0 max 255\n") != 1 {
		t.Fatal("spin")
	}
	e := u.searcher
	if err := e.ConfigureThreads(2); err != nil {
		t.Fatal(err)
	}
	e.NewGame()
	m := adapterLegalMove(t, newUCIStartingPosition(), "g1f3")
	for _, tc := range []struct {
		arg  string
		want int
	}{
		{"0", 0}, {"bad", 0}, {"255", 255}, {"256", 255}, {"255", 255}, {"-1", 0}, {"0", 0}, {"1", 1}, {"2", 2}, {"4", 4}, {"8", 8}, {"16", 16}, {"32", 32}, {"64", 64}, {"128", 128}, {"255", 255}, {"0", 0},
	} {
		changed := v2BundleHistory != tc.want
		e.TTStore(123, m, 42, 4, Exact, false)
		for _, w := range e.configuredWorkers() {
			h := &w.history.v2state().hist
			h.main[0][G1][F3][0], h.pawn[0][WhiteKnight][F3], h.capture[WhiteKnight][F3][Pawn] = 7, 7, 7
			h.cont[BlackPawn][A6][WhiteKnight][F3], h.lowPly[0][G1][F3] = 7, 7
			h.counter[BlackPawn][A6] = m
			w.history.SetLastMovePlayed(m)
		}
		out.Reset()
		u.handleCommand("setoption name v2_bundlehistory value "+tc.arg, &out)
		u.handleCommand("getoption name V2_BundleHistory", &out)
		if !strings.Contains(out.String(), fmt.Sprintf("V2_BundleHistory = %d\n", tc.want)) {
			t.Fatal(out.String())
		}
		if _, _, _, _, hit, _ := e.TTProbe(123); hit == changed {
			t.Fatal("TT reset", tc)
		}
		for _, w := range e.configuredWorkers() {
			h := &w.history.v2state().hist
			n, last := int16(7), m
			if changed {
				n, last = 0, EmptyMove
			}
			if h.main[0][G1][F3][0] != n || h.cont[BlackPawn][A6][WhiteKnight][F3] != n || h.pawn[0][WhiteKnight][F3] != n ||
				h.capture[WhiteKnight][F3][Pawn] != n || h.lowPly[0][G1][F3] != n ||
				h.counter[BlackPawn][A6] != last || w.history.GetLastMovePlayed() != last {
				t.Fatal("worker reset", tc)
			}
		}
	}
	u.handleCommand("position startpos moves g1f3 g8f6 f3g1 f6g8", &out)
	if u.position.Hash() != newUCIStartingPosition().Hash() || len(u.position.Positions) < 4 {
		t.Fatal("repetition history")
	}
	u.handleCommand("go infinite", &out)
	waitUCIRunning(t, u)
	u.handleCommand("setoption name V2_BundleHistory value 255", &out)
	if u.isSearching() || v2BundleHistory != 255 {
		t.Fatal("active search not joined")
	}
}

func TestV2BundleLimits(t *testing.T) {
	setSearchOptionForTest(t, &v2BundleHistory, 255)
	s := new(v2State)
	pos := bundlePosition(t, s)
	// Distinct synthetic targets fill the recorded list independently of legality.
	winner := NewMove(B1, C3, WhiteKnight, NoPiece, NoType, 0)
	noisy := NewMove(G1, F3, WhiteKnight, BlackPawn, NoType, Capture)
	main := func(m Move) int { return int(*s.mainEntryDirect(pos, White, m)) }
	for _, tc := range []struct{ mask, d, q, score, first, last, sum, bonus int }{
		{0, 4, 8, 0, 836, 836, 6688, 721}, {32, 4, 8, 0, 724, 724, 5792, 721}, {64, 4, 8, 0, 836, 445, 4848, 721},
		{96, 4, 8, 0, 724, 386, 4198, 721}, {255, 4, 8, 0, 724, 386, 4198, 721},
		{32, 1, 12, 0, 3, 3, 36, 151}, {32, 1, 13, 0, 0, 0, 0, 151}, {32, 4, 53, 0, 4, 4, 212, 721},
		{96, 4, 53, 0, 4, 0, -1, 721}, {96, 4, 54, 0, 0, 0, 0, 721},
		{96, 8, 63, 0, 508, 58, -1, 1481}, {96, 8, 64, 0, 492, 55, -1, 1481},
		{255, 4, 1, 100, 836, 836, 836, 721}, {255, 4, 1, 101, 1055, 1055, 1055, 911}, {255, 10, 1, 0, 1500, 1500, 1500, 1716},
	} {
		v2BundleHistory = tc.mask
		s.hist.clear()
		var p v2Picker
		for i := 0; i < tc.q; i++ {
			p.quiets[i] = NewMove(Square((i+1)%64), Square(i), WhiteRook, NoPiece, NoType, 0)
		}
		p.nQuiets = min(64, tc.q+1)
		if tc.q < 64 {
			p.quiets[tc.q] = winner
		}
		if tc.mask == 255 && tc.q == 8 {
			p.noisy[0], p.nNoisy = noisy, 1
		}
		s.fr(6).moveCount = tc.q + 1 + p.nNoisy
		s.updateNodeHistories(pos, &p, 6, tc.d, -100, 0, tc.score, winner, EmptyMove, true, false)
		sum := 0
		for i, m := range p.quiets[:tc.q] {
			v := -main(m)
			if v < 0 || i == 0 && v != tc.first || i == tc.q-1 && v != tc.last {
				t.Fatalf("%+v i=%d magnitude=%d", tc, i, v)
			}
			sum += v
		}
		if main(winner) != tc.bonus || tc.sum >= 0 && sum != tc.sum {
			t.Fatalf("%+v reward=%d sum=%d", tc, main(winner), sum)
		}
		if p.nNoisy == 1 {
			last := bundleCells(s, pos, p.quiets[7])
			for i, want := range []int16{-386, -386, -386, -289, -386, -96} {
				if *last[i] != want {
					t.Fatal("mixed loser", i, *last[i])
				}
			}
			if s.captHist(noisy) != -890 {
				t.Fatal("noisy inherited quiet discount")
			}
		}
	}
	v2BundleHistory = 255
	for _, tc := range []struct {
		d, m, loss int
		outside    bool
	}{
		{4, 14, 846, false}, {4, 15, 836, false}, {4, 16, 826, false}, {4, 33, 640, true}, {4, 32, 651, false},
		{1, 32, 0, false}, {7, 2, 1500, false}, {8, 16, 1490, false},
	} {
		s.hist.clear()
		p := v2Picker{nNoisy: min(tc.m, 32)}
		for i := range p.noisy[:p.nNoisy] {
			p.noisy[i] = NewMove(A1, Square(i), WhiteRook, BlackPawn, NoType, Capture)
		}
		if !tc.outside {
			p.noisy[p.nNoisy-1] = noisy
		}
		s.fr(6).moveCount = tc.m
		s.updateNodeHistories(pos, &p, 6, tc.d, -100, 0, 0, noisy, EmptyMove, true, false)
		if s.captHist(noisy) != v2HistBonus(tc.d) {
			t.Fatal("noisy reward", tc)
		}
		for _, m := range p.noisy[:tc.m-1] {
			if s.captHist(m) != -tc.loss {
				t.Fatal(tc, s.captHist(m))
			}
		}
	}
	for _, tc := range []struct {
		before int16
		step   int
		after  int16
	}{
		{0, 20000, 16384}, {0, -20000, -16384}, {16383, 1, 16384}, {-16383, -1, -16384},
		{16384, 721, 16384}, {-16384, -836, -16384}, {-1000, 721, -235}, {910, 0, 910},
	} {
		v := tc.before
		v2Gravity(&v, tc.step)
		if v != tc.after {
			t.Fatal(tc, v)
		}
	}
}

func TestV2BundlePopulations(t *testing.T) {
	setSearchOptionForTest(t, &v2BundleHistory, 255)
	setSearchOptionForTest(t, &v2HistFeedback, 0)
	s := new(v2State)
	pos := bundlePosition(t, s)
	x, y, z := adapterLegalMove(t, pos, "g1f3"), adapterLegalMove(t, pos, "b1c3"), adapterLegalMove(t, pos, "e2e4")
	c := NewMove(G1, F3, WhiteKnight, BlackPawn, NoType, Capture)
	f := s.fr(6)
	run := func(d, score int, best Move, quiets, noisy []Move) {
		s.hist.clear()
		f.killerStore = EmptyMove
		p := v2Picker{nQuiets: len(quiets), nNoisy: len(noisy)}
		copy(p.quiets[:], quiets)
		copy(p.noisy[:], noisy)
		f.moveCount = p.nQuiets + p.nNoisy
		s.updateNodeHistories(pos, &p, 6, d, -100, 0, score, best, EmptyMove, true, false)
	}
	main := func(m Move) int16 { return *s.mainEntryDirect(pos, White, m) }
	run(3, 101, x, []Move{x}, nil)
	if main(x) != 0 || f.killerStore != x || s.hist.counter[BlackPawn][B6] != x {
		t.Fatal("shallow guard")
	}
	run(4, 0, x, []Move{x}, nil)
	if main(x) != 721 {
		t.Fatal("single winner")
	}
	run(4, 0, x, []Move{x}, []Move{c})
	if s.captHist(c) != -978 {
		t.Fatal("quiet cutoff noisy loser")
	}
	run(4, 0, c, []Move{x, y}, []Move{c})
	if main(x) != 0 || main(y) != 0 || s.captHist(c) != 721 {
		t.Fatal("capture cutoff quiet population")
	}
	run(4, -10, x, []Move{y, x, z}, []Move{c})
	if main(x) != 0 || main(y) != 0 || s.captHist(c) != 0 {
		t.Fatal("unexpected exact feedback")
	}
	f.mainHist = new(int16)
	run(4, -100, EmptyMove, []Move{y, x}, nil)
	if *f.mainHist != 360 || s.contAt(5, 1)[BlackPawn][B6] != 360 || s.contAt(5, 4)[BlackPawn][B6] != 0 || main(y) != 0 {
		t.Fatal("fail-low")
	}
	v2HistFeedback = 1
	run(3, -10, x, []Move{x}, nil)
	if main(x) != 531 || f.killerStore != EmptyMove {
		t.Fatal("exact shallow")
	}
	run(4, -10, x, []Move{y, x, z}, []Move{c})
	if main(x) != 721 || main(y) != -820 || main(z) != -728 || f.killerStore != EmptyMove || s.captHist(c) != -836 {
		t.Fatal("exact population")
	}
	for _, mask := range []int{0, 255} {
		v2BundleHistory = mask
		for _, tt := range []bool{false, true} {
			s.hist.clear()
			s.fr(5).moveCount = 1
			s.penalizePriorMove(6, 4, tt)
			if got := int(s.contAt(5, 4)[BlackPawn][B6]); got != -v2HistMalus(4+b2i(tt))/2 {
				t.Fatal("prior penalty", got)
			}
		}
	}
}

func TestV2BundleKeys(t *testing.T) {
	setSearchOptionForTest(t, &v2BundleHistory, 1)
	s := new(v2State)
	var p v2Picker
	for index, fen := range []string{"8/8/8", "8/8/4n3", "7n/8/8", "7n/8/4n3"} {
		pos := n3cPosition(t, "4k3/8/8/8/"+fen+"/4K1N1 w - - 0 1")
		m := adapterLegalMove(t, pos, "g1f3")
		buckets := &s.hist.main[White][G1][F3]
		orig := [4]int16{100, 200, 300, 400}
		*buckets = orig
		p.haveThreat, p.threats, p.pawnThreat = true, ^uint64(0), ^uint64(0)
		s.pickerInit(&p, s.fr(0), EmptyMove)
		for {
			move := s.next(&p, pos, 0, false, nil, 4, 0)
			if move == EmptyMove {
				t.Fatal("missing knight")
			}
			if move == m {
				break
			}
		}
		if p.scores[p.idx-1] != int32(150*(index+1)) {
			t.Fatal("threat", index, p.scores[p.idx-1])
		}
		if s.mainEntry(&p, White, m) != &buckets[index] || s.mainEntryDirect(pos, White, m) != &buckets[index] {
			t.Fatal("threat address")
		}
		s.updateQuietWithPolicy(&p, pos, 0, m, 721, 0)
		v2Gravity(&orig[index], 721)
		if *buckets != orig {
			t.Fatal("slice", *buckets)
		}
		s.hist.clear()
	}
	s = new(v2State)
	pos := bundlePosition(t, s)
	x := adapterLegalMove(t, pos, "g1f3")
	pawn := adapterLegalMove(t, pos, "d2d4")
	b := s.pawnBucket(pos)
	ep, tag, hc, _ := pos.MakeMove(pawn)
	other := s.pawnBucket(pos)
	pos.UnMakeMove(pawn, tag, ep, hc)
	if b == other {
		t.Fatal("bucket collision")
	}
	s.hist.pawn[b][WhiteKnight][F3], s.hist.pawn[other][WhiteKnight][F3] = 601, -601
	v2BundleHistory = 4
	if bundleOrder(s, pos, 6, EmptyMove, nil)[0] != (bundlePick{x, 601, 300}) {
		t.Fatal("pawn bucket")
	}
	s.updateQuietWithPolicy(&v2Picker{}, pos, 6, x, 721, 0)
	if s.hist.pawn[other][WhiteKnight][F3] != -601 || s.hist.pawn[b][WhiteKnight][F3] <= 601 {
		t.Fatal("wrong pawn write")
	}
}

func TestV2BundleAliases(t *testing.T) {
	setSearchOptionForTest(t, &v2BundleHistory, 24)
	s := new(v2State)
	pos := bundlePosition(t, s)
	x := adapterLegalMove(t, pos, "g1f3")
	shared := s.contAt(6, 2)
	s.fr(6).cont = nil
	for _, tc := range []struct {
		step int
		want [3]int16
	}{
		{721, [3]int16{1677, 2162, 2319}}, {-836, [3]int16{113, -518, -721}},
	} {
		for i, want := range tc.want {
			// Replay each prefix on the same address to expose intermediate damping.
			s.fr(3).cont, s.fr(1).cont = nil, nil
			if i >= 1 {
				s.fr(3).cont = shared
			}
			if i >= 2 {
				s.fr(1).cont = shared
			}
			shared[WhiteKnight][F3] = 1000
			s.updateQuietWithPolicy(&v2Picker{}, pos, 6, x, tc.step, 24)
			if got := shared[WhiteKnight][F3]; got != want {
				t.Fatal(i, got)
			}
		}
	}
	for _, present := range []int{0, 1, 2, 3} {
		var k4, k6 v2ContTable
		s.fr(3).cont, s.fr(1).cont = nil, nil
		if present&1 != 0 {
			s.fr(3).cont = &k4
		}
		if present&2 != 0 {
			s.fr(1).cont = &k6
		}
		k4[WhiteKnight][F3-1], k6[WhiteKnight][F3+1] = 99, -99
		s.updateQuietWithPolicy(&v2Picker{}, pos, 6, x, 721, 24)
		if k4[WhiteKnight][F3] != int16(540*(present&1)) || k6[WhiteKnight][F3] != int16(180*(present>>1)) ||
			k4[WhiteKnight][F3-1] != 99 || k6[WhiteKnight][F3+1] != -99 {
			t.Fatal("lag routing")
		}
	}
	pos = n3cPosition(t, "4k3/p7/8/8/8/8/P7/1N1NK3 w - - 0 1")
	a, b := adapterLegalMove(t, pos, "b1c3"), adapterLegalMove(t, pos, "d1c3")
	s.hist.clear()
	s.fr(0).moveCount = 2
	s.updateNodeHistories(pos, &v2Picker{quiets: [64]Move{a, b}, nQuiets: 2}, 0, 4, -100, 0, 0, b, EmptyMove, true, false)
	if *s.mainEntryDirect(pos, White, a) != -836 || *s.mainEntryDirect(pos, White, b) != 721 || s.hist.pawn[s.pawnBucket(pos)][WhiteKnight][C3] != -151 {
		t.Fatal("aliased pawn write order")
	}
	_, info, state := v2LMRTestState(t, 4)
	bundlePosition(t, state)
	state.fr(0).killerStore = x
	info.history.SetLastMovePlayed(a)
	state.prepare(info)
	for i := range state.frames {
		if i == v2Off {
			if state.fr(0).cont != state.hist.continuation(a, false) || state.fr(0).killerStore != x || v2KillerBonus != 0 {
				t.Fatal("root seed")
			}
		} else if state.frames[i].cont != nil {
			t.Fatal("stale frame", i)
		}
	}
}

func TestV2BundleTT(t *testing.T) {
	setSearchOptionForTest(t, &v2ParentStatPrune, 1)
	setSearchOptionForTest(t, &v2RFPDepth, 0)
	setSearchOptionForTest(t, &v2BundleHistory, 0)
	for _, mask := range []int{0, 255} {
		v2BundleHistory = mask
		for _, direct := range []bool{true, false} {
			pos, info, s := v2LMRTestState(t, 4)
			x := adapterLegalMove(t, pos, "h2h3")
			k4, k6 := new(v2ContTable), new(v2ContTable)
			s.fr(3).cont, s.fr(1).cont = k4, k6
			key := s.key(pos.Hash(), pos.HalfMoveClock)
			info.tt.Set(key, x, 0, int8(3+b2i(direct)), LowerBound, false)
			p := &s.pickers[0]
			p.nQuiets, p.nNoisy = 5, 7
			starts := 0
			s.searchObserver = func(at, depth, alpha, beta int) {
				if at == 7 {
					starts++
					if s.fr(at).move != x || p.idx != 0 || !p.ttYielded {
						t.Fatal("TT not first")
					}
					info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), EmptyMove, 0, 10, Exact, false)
				}
			}
			score := s.search(pos, info, 4, 6, -1, 0, false)
			if score != 0 || starts != b2i(!direct) || s.fr(6).moveCount != starts || *s.mainEntryDirect(pos, White, x) != 721 {
				t.Fatal("TT", score, starts)
			}
			if !direct && (p.nQuiets != 1 || p.quiets[0] != x || p.nNoisy != 0) {
				t.Fatal("TT start list")
			}
			extra := int16(180 * b2i(!direct && mask != 0))
			if k4[WhitePawn][H3] != 360+extra || k6[WhitePawn][H3] != extra {
				t.Fatal("TT writer")
			}
		}
	}
	pos := newUCIStartingPosition()
	s := new(v2State)
	x := adapterLegalMove(t, pos, "g1f3")
	*s.mainEntryDirect(pos, White, x) = 600
	for _, tt := range []Move{x, EmptyMove, NewMove(G1, G5, WhiteKnight, NoPiece, NoType, 0)} {
		var p v2Picker
		s.pickerInit(&p, s.fr(0), tt)
		if s.next(&p, pos, 0, false, nil, 4, 0) != x || p.ttYielded != (tt == x) || s.firstMoveStat(&p, pos, x, 0) != 600 {
			t.Fatal("TT stat")
		}
		if s.next(&p, pos, 0, false, nil, 4, 0) == x || p.idx < 1 {
			t.Fatal("duplicate TT")
		}
	}
	pos = n3cPosition(t, "4k3/8/8/1p4p1/2P2P2/8/8/4K3 w - - 0 1")
	c := adapterLegalMove(t, pos, "c4b5")
	s.updateCapture(c, 99)
	var p v2Picker
	s.pickerInit(&p, s.fr(0), c)
	if s.next(&p, pos, 0, false, nil, 4, 0) != c || !p.ttYielded || s.firstMoveStat(&p, pos, c, 0) != 99 {
		t.Fatal("capture TT")
	}
	if s.next(&p, pos, 0, false, nil, 4, 0) == c || s.next(&p, pos, 0, true, nil, 4, 0) != EmptyMove || p.nQuiets != 0 {
		t.Fatal("truncated stage")
	}
}

func bundleUnwound(t *testing.T, s *v2State, pos *Position, info *SearchInfo, before pvPositionSnapshot, rep int) {
	t.Helper()
	assertPVPositionRestored(t, pos, before)
	if s.top != 0 || info.RepStackLen != rep || info.evaluator.evaluationDepth() != 0 {
		t.Fatal("unbalanced search")
	}
	p := &s.pickers[0]
	s.pickerInit(p, s.fr(0), EmptyMove)
	if p.nQuiets != 0 || p.nNoisy != 0 || p.ttYielded || p.haveThreat {
		t.Fatal("stale picker")
	}
}

func TestV2BundleRetryAndStop(t *testing.T) {
	t.Cleanup(v2EnsureLMR)
	setSearchOptionForTest(t, &v2LRQuietBase, 3072)
	setSearchOptionForTest(t, &v2LRPV, 0)
	setSearchOptionForTest(t, &v2ParentStatPrune, 1)
	for _, once := range []int{0, 1} {
		for _, stage := range []string{"off", "complete", "probe", "retry", "pv", "budget"} {
			t.Run(fmt.Sprintf("%d/%s", once, stage), func(t *testing.T) {
				setSearchOptionForTest(t, &NodeCountOnce, once)
				setSearchOptionForTest(t, &v2BundleHistory, 255*b2i(stage != "off"))
				pos, info, s := v2LMRTestState(t, 4)
				before, rep := snapshotPVPosition(pos), info.RepStackLen
				key := s.key(pos.Hash(), pos.HalfMoveClock)
				first := adapterLegalMove(t, pos, "h2h3")
				second := adapterLegalMove(t, pos, "g2g3")
				info.tt.Set(key, first, 0, 3, LowerBound, false)
				a, b := s.mainEntryDirect(pos, White, first), s.mainEntryDirect(pos, White, second)
				*b = 100
				k1, k4, k6 := new(v2ContTable), new(v2ContTable), new(v2ContTable)
				s.fr(6).cont, s.fr(3).cont, s.fr(1).cont = k1, k4, k6
				p := &s.pickers[0]
				var depths []int
				s.moveLoopObserver = func(at int) {
					if at == 6 && stage == "budget" && once == 1 {
						// Exhaust the budget after node entry, before admission.
						info.Nodes, info.maxNodes = 1, 1
					}
				}
				s.searchObserver = func(at, d, alpha, beta int) {
					if at != 7 || s.fr(7).move != second {
						return
					}
					if p.nQuiets != 2 || p.quiets[0] != first || p.quiets[1] != second || s.fr(7).statScore != 100 {
						t.Fatal("start list or later H")
					}
					depths = append(depths, d)
					if len(depths) > 3 {
						t.Fatal("duplicate retry")
					}
					phase := []string{"probe", "retry", "pv"}[len(depths)-1]
					if stage == phase {
						info.Stopped = true
					}
					if stage == "budget" && once == 0 && phase == "pv" {
						info.maxNodes = info.Nodes + 1
					}
					// The first move raised alpha to zero. A narrow exact hit makes
					// the second move beat it on each invocation, including PV.
					if beta-alpha != 1 {
						t.Fatal("unexpected window", alpha, beta)
					}
					info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), EmptyMove, -10, 20, Exact, false)
				}
				score := s.search(pos, info, 4, 6, -1, 1, false)
				t.Logf("second move depths %v score %d starts %d K1/K4/K6 %d/%d/%d", depths, score, p.nQuiets, k1[WhitePawn][G3], k4[WhitePawn][G3], k6[WhitePawn][G3])
				_, _, d, _, hit, _ := info.tt.Get(key)
				if stage == "complete" || stage == "off" {
					if info.Stopped || score != 10 || !slices.Equal(depths, []int{1, 2, 2}) || !hit || d != 4 || p.nQuiets != 2 || s.fr(6).moveCount != 2 {
						t.Fatal("unbroken retry")
					}
					want := int16(v2HistBonus(2))
					v2Gravity(&want, 721)
					if k1[WhitePawn][G3] != want || k4[WhitePawn][G3] != int16(360+180*b2i(stage == "complete")) || *a != -836 || *b != 817 {
						t.Fatal("special or ordinary feedback", want, *a, *b)
					}
				} else {
					if !info.Stopped || score != 0 || !hit || d != 3 || *a != 0 || *b != 100 || k4[WhitePawn][G3] != 0 || k6[WhitePawn][G3] != 0 || s.fr(6).killerStore != EmptyMove {
						t.Fatal("stopped parent flushed", *a, *b, d)
					}
					count := map[string]int{"probe": 1, "retry": 2, "pv": 3, "budget": 3 * (1 - once)}[stage]
					if len(depths) != count || k1[WhitePawn][G3] != int16(b2i(count == 3)*v2HistBonus(2)) {
						t.Fatal("stop site")
					}
				}
				bundleUnwound(t, s, pos, info, before, rep)
			})
		}
	}
}

func TestV2BundleSingular(t *testing.T) {
	setSearchOptionForTest(t, &v2BundleHistory, 255)
	setSearchOptionForTest(t, &v2RFPDepth, 0)
	for _, once := range []int{0, 1} {
		for _, stop := range []bool{false, true} {
			setSearchOptionForTest(t, &NodeCountOnce, once)
			pos, info, s := v2LMRTestState(t, 6)
			before, rep := snapshotPVPosition(pos), info.RepStackLen
			x := adapterLegalMove(t, pos, "h2h3")
			key := s.key(pos.Hash(), pos.HalfMoveClock)
			info.tt.Set(key, x, 100, 5, LowerBound, false)
			var outer v2Picker
			alternatives := 0
			s.searchObserver = func(at, d, alpha, beta int) {
				if s.fr(1).excluded != x {
					return
				}
				if at == 1 {
					outer = s.pickers[0]
				}
				if at == 2 {
					if s.top != 2 || s.fr(2).move == x || slices.Contains(s.pickers[1].quiets[:s.pickers[1].nQuiets], x) {
						t.Fatal("excluded start")
					}
					alternatives++
					if stop {
						info.Stopped = true
					}
					info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), EmptyMove, -400, 20, Exact, false)
				}
			}
			score := s.search(pos, info, 6, 1, 79, 80, false)
			if alternatives == 0 || info.Stopped != stop || s.pickers[0] != outer || s.fr(1).excluded != EmptyMove || s.fr(1).moveCount != 0 || !stop && score != 93 {
				t.Fatal("singular restoration", alternatives, score)
			}
			if _, _, d, _, hit, _ := info.tt.Get(key); !hit || d != 5 || *s.mainEntryDirect(pos, White, x) != 0 {
				t.Fatal("outer tail")
			}
			bundleUnwound(t, s, pos, info, before, rep)
		}
	}
}

func TestV2BundleSpecialMoves(t *testing.T) {
	setSearchOptionForTest(t, &v2BundleHistory, 255)
	for _, tc := range []struct {
		fen, moves string
		victim     int
	}{
		{"rnbqkbnr/1pp1pppp/p7/3pP3/8/8/PPPP1PPP/RNBQKBNR w KQkq d6 0 3", "e5d6", int(Pawn)},
		{"r3k2r/ppp2ppp/8/8/8/8/PPP2PPP/R3K2R b KQkq - 0 15", "e8c8 e8g8", -1},
		{"4k3/P7/8/8/8/8/7p/4K3 w - - 0 45", "a7a8q a7a8r a7a8b a7a8n", 0},
		{"1r2k3/P7/8/8/8/8/6p1/4K3 w - - 0 45", "a7b8q a7b8r a7b8b a7b8n", int(Rook)},
	} {
		pos := n3cPosition(t, tc.fen)
		s := new(v2State)
		for _, name := range strings.Fields(tc.moves) {
			s.hist.clear()
			m := adapterLegalMove(t, pos, name)
			order := bundleOrder(s, pos, 0, m, nil)
			if !slices.ContainsFunc(order, func(p bundlePick) bool { return p.move == m }) {
				t.Fatal("missing special", name)
			}
			var p v2Picker
			s.fr(0).moveCount = 1
			s.updateNodeHistories(pos, &p, 0, 4, -100, 0, 0, m, m, true, false)
			main := *s.mainEntryDirect(pos, pos.Turn(), m)
			if tc.victim < 0 {
				if !v2Quiet(m) || main != 721 || s.captHist(m) != 0 {
					t.Fatal("castle", name)
				}
			} else if v2Quiet(m) || main != 0 || s.hist.pawn[s.pawnBucket(pos)][m.MovingPiece()][m.Destination()] != 0 ||
				v2CapturedType(m) != tc.victim || s.captHist(m) != 721 {
				t.Fatal("capture key", name)
			}
		}
	}
	for _, fen := range []string{"k3r3/8/8/3pP3/8/8/8/4K3 w - d6 0 20", "4r1k1/5ppp/8/8/8/8/3B1PPP/4K3 w - - 1 31"} {
		pos, info := newProbcutContractStateForFEN(t, fen, 2)
		s := info.history.v2state()
		s.prepare(info)
		before := snapshotPVPosition(pos)
		legal := GenerateLegalMoves(pos)
		if pos.IsInCheck() != strings.HasPrefix(fen, "4r1") {
			t.Fatal("check state")
		}
		if !pos.IsInCheck() {
			ep := NewMove(E5, D6, WhitePawn, BlackPawn, NoType, EnPassant|Capture)
			info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), ep, 0, 1, LowerBound, false)
			if !slices.ContainsFunc(bundleOrder(s, pos, 0, ep, nil), func(p bundlePick) bool { return p.move == ep }) {
				t.Fatal("missing pinned candidate")
			}
		}
		s.searchObserver = func(at, _, _, _ int) {
			if at == 1 && !slices.Contains(legal, s.fr(1).move) {
				t.Fatal("illegal start", s.fr(1).move.ToString())
			}
		}
		s.search(pos, info, 2, 0, -v2Inf, v2Inf, false)
		if !slices.Contains(legal, s.rootBest) {
			t.Fatal("illegal result")
		}
		bundleUnwound(t, s, pos, info, before, 0)
	}
}

func TestV2BundleRestrictedAndInterrupted(t *testing.T) {
	setSearchOptionForTest(t, &v2BundleHistory, 255)
	for _, once := range []int{0, 1} {
		setSearchOptionForTest(t, &NodeCountOnce, once)
		pos, info := newProbcutContractStateForFEN(t, pvStartFEN, 4)
		s := info.history.v2state()
		s.prepare(info)
		before := snapshotPVPosition(pos)
		x, y, z := adapterLegalMove(t, pos, "g1f3"), adapterLegalMove(t, pos, "b1c3"), adapterLegalMove(t, pos, "a2a3")
		info.rootLines = []rootPVLine{{move: z}, {move: x}}
		info.tt.Set(s.key(pos.Hash(), 0), z, 42, 10, Exact, true)
		allowed := []Move{x, y}
		var passes [2][]Move
		s.searchObserver = func(at, _, _, _ int) {
			if at == 1 {
				sel := s.rootSelection
				m := s.fr(1).move
				if !slices.Contains(sel.moves, m) || sel.preferred == z {
					t.Fatal("disallowed start")
				}
				i := b2i(sel.additionalPass)
				passes[i] = append(passes[i], m)
			}
		}
		lines := s.searchRootLines(pos, info, allowed, 2, 2, true)
		if len(lines) != 2 || lines[0].move == lines[1].move || len(passes[0]) != 2 || len(passes[1]) != 1 ||
			passes[1][0] == lines[0].move || s.rootSelection != nil {
			t.Fatal("MultiPV exclusions", passes)
		}
		bundleUnwound(t, s, pos, info, before, 0)
		s.searchObserver = nil
		info.tt.Clear()
		s.clear()
		info.rootLines = nil
		var best Move
		var score int
		v2IterativeDeepening(pos, 4, func(i *SearchInfo) {
			if i.Depth == 2 {
				best, score = i.BestMove, i.BestScore
				i.control.RequestStop()
			}
		}, info)
		if !info.Stopped || best == EmptyMove || info.Depth != 2 || info.BestMove != best || info.BestScore != score || s.fr(0).moveCount <= 2 {
			t.Fatal("lost completed result")
		}
		bundleUnwound(t, s, pos, info, before, 0)
	}
}

func TestV2BundleStoppedCapture(t *testing.T) {
	setSearchOptionForTest(t, &v2BundleHistory, 255)
	for _, once := range []int{0, 1} {
		setSearchOptionForTest(t, &NodeCountOnce, once)
		pos, info := newProbcutContractStateForFEN(t, "4k3/8/8/1p4p1/2P2P2/8/8/4K3 w - - 0 1", 4)
		s := info.history.v2state()
		s.prepare(info)
		before := snapshotPVPosition(pos)
		x, y := adapterLegalMove(t, pos, "c4b5"), adapterLegalMove(t, pos, "f4g5")
		key := s.key(pos.Hash(), pos.HalfMoveClock)
		info.tt.Set(key, x, 0, 3, LowerBound, false)
		s.searchObserver = func(at, d, alpha, beta int) {
			if at != 1 {
				return
			}
			if s.fr(1).move == y {
				info.Stopped = true
			} else {
				// Keep the first child's descendants from training the same capture.
				info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), EmptyMove, 2, 10, Exact, false)
			}
		}
		s.search(pos, info, 4, 0, -1, 0, false)
		p := &s.pickers[0]
		if !info.Stopped || p.nNoisy != 2 || p.noisy[0] != x || p.noisy[1] != y || s.captHist(x) != 0 || s.captHist(y) != 0 {
			t.Fatal("noisy stop", p.nNoisy, s.captHist(x), s.captHist(y))
		}
		if _, _, d, _, hit, _ := info.tt.Get(key); !hit || d != 3 {
			t.Fatal("stopped TT store")
		}
		bundleUnwound(t, s, pos, info, before, 0)
	}
}
