package engine

import "testing"

func TestV2HistFeedbackPriorPenalty(t *testing.T) {
	old := v2HistFeedback
	t.Cleanup(func() { v2HistFeedback = old })
	quiet := NewMove(G1, F3, WhiteKnight, NoPiece, NoType, 0)
	capture := NewMove(G1, F3, WhiteKnight, BlackPawn, NoType, Capture)
	const depth, ply = 3, 3
	for _, tc := range []struct {
		name        string
		enabled     int
		ttCutoff    bool
		previousHit bool
		count       int
		move        Move
		want        int
	}{
		{"TT first", 1, true, false, 1, quiet, -v2HistMalus(depth + 1)},
		{"TT second", 1, true, true, 2, quiet, -v2HistMalus(depth + 1)},
		{"TT late", 1, true, false, 3, quiet, 0},
		{"TT capture", 1, true, false, 1, capture, 0},
		{"TT disabled", 0, true, false, 1, quiet, 0},
		{"searched first without hit", 1, false, false, 1, quiet, -v2HistMalus(depth)},
		{"searched second with hit", 1, false, true, 2, quiet, -v2HistMalus(depth)},
		{"searched first with hit", 1, false, true, 1, quiet, 0},
		{"searched second without hit", 1, false, false, 2, quiet, 0},
		{"searched capture", 1, false, false, 1, capture, 0},
		{"searched null", 1, false, false, 1, EmptyMove, 0},
		{"searched disabled", 0, false, false, 1, quiet, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v2HistFeedback = tc.enabled
			s := new(v2State)
			s.fr(ply).move = tc.move
			prev := s.fr(ply - 1)
			prev.moveCount, prev.ttHit = tc.count, tc.previousHit
			prev.cont = &s.hist.cont[BlackKnight][C6]
			want := new(v2History)
			want.cont[BlackKnight][C6][WhiteKnight][F3] = int16(tc.want)
			s.penalizePriorMove(ply, depth, tc.ttCutoff)
			if s.hist != *want {
				t.Fatalf("prior continuation = %d, want %d, and no other changes", prev.cont[WhiteKnight][F3], tc.want)
			}
		})
	}
}

func TestV2HistFeedbackFailLow(t *testing.T) {
	old := v2HistFeedback
	t.Cleanup(func() { v2HistFeedback = old })
	pos, _ := newProbcutContractStateForFEN(t, "4k1n1/8/8/8/8/5N2/8/4K3 b - - 1 1", 6)
	tt := adapterLegalMove(t, pos, "g8f6")
	quiet := NewMove(G1, F3, WhiteKnight, NoPiece, NoType, 0)
	const ply = 3
	for _, tc := range []struct {
		name                      string
		enabled, depth, prevCount int
		count, score, currentEval int
		previousEval, stat        int
		allNode, inCheck, prior   bool
		context                   int
		ttReward                  bool
	}{
		{"all terms", 1, 6, 9, 2, 0, 47, -44, -10000, false, false, true, 667, true},
		{"below thresholds", 1, 5, 8, 1, 0, 46, -43, 0, true, false, true, 0, false},
		{"in check", 1, 5, 8, 2, 0, 47, -43, 0, true, true, true, 0, false},
		{"negative stat adjustment", 1, 5, 8, 2, 0, 47, -43, 1000, false, false, true, 136, true},
		{"TT fallback", 1, 5, 8, 2, 0, 46, -43, 0, false, false, false, 0, true},
		{"disabled with prior", 0, 6, 9, 2, 0, 47, -44, -10000, false, false, true, 0, false},
		{"disabled without prior", 0, 6, 9, 2, 0, 47, -44, -10000, false, false, false, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v2HistFeedback = tc.enabled
			s := new(v2State)
			f, prev := s.fr(ply), s.fr(ply-1)
			f.moveCount, f.staticEval, f.inCheck = tc.count, tc.currentEval, tc.inCheck
			prev.moveCount, prev.staticEval = tc.prevCount, tc.previousEval
			f.statScore = int32(tc.stat)
			prev.cont = &s.hist.cont[BlackKnight][C6]
			want := new(v2State)
			bonus := v2HistBonus(tc.depth)
			if tc.prior {
				f.move, f.mainHist = quiet, &s.hist.main[White][G1][F3][0]
				main, cont, pawn := bonus*tc.context/180, bonus*tc.context/116, bonus*tc.context/25
				if tc.enabled == 0 {
					main, cont, pawn = bonus/2, bonus/2, 0
				}
				want.hist.main[White][G1][F3][0] = int16(main)
				want.hist.cont[BlackKnight][C6][WhiteKnight][F3] = int16(cont)
				want.hist.pawn[s.pawnBucket(pos)][WhiteKnight][F3] = int16(min(pawn, v2HistLimit))
			}
			if tc.ttReward {
				*want.mainEntryDirect(pos, Black, tt) = int16(bonus / 4)
			}
			s.updateNodeHistories(pos, &v2Picker{}, ply, tc.depth, tc.score, tc.score+1, tc.score, EmptyMove, tt, false, !tc.allNode)
			if s.hist != want.hist {
				t.Fatalf("history mismatch: continuation %d, pawn %d, TT main %d",
					prev.cont[WhiteKnight][F3], s.hist.pawn[s.pawnBucket(pos)][WhiteKnight][F3], *s.mainEntryDirect(pos, Black, tt))
			}
		})
	}
}

func TestV2HistFeedbackExactPV(t *testing.T) {
	old := v2HistFeedback
	t.Cleanup(func() { v2HistFeedback = old })
	pos, _ := newProbcutContractStateForFEN(t, "4k3/8/8/8/8/8/8/4K1N1 w - - 0 1", 2)
	move := adapterLegalMove(t, pos, "g1f3")
	for _, tc := range []struct {
		name    string
		enabled int
		pv      bool
		best    Move
		want    bool
	}{
		{"one shallow PV move", 1, true, move, true},
		{"disabled", 0, true, move, false},
		{"non-PV", 1, false, move, false},
		{"no best move", 1, true, EmptyMove, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v2HistFeedback = tc.enabled
			s, want := new(v2State), new(v2State)
			const depth, ply = 2, 0
			s.fr(ply).moveCount = 1
			if tc.want {
				bonus := int16(v2HistBonus(depth))
				*want.mainEntryDirect(pos, White, move) = bonus
				want.hist.pawn[s.pawnBucket(pos)][WhiteKnight][F3] = bonus
			}
			s.updateNodeHistories(pos, &v2Picker{}, ply, depth, -1, 1, 0, tc.best, EmptyMove, tc.pv, false)
			if s.hist != want.hist {
				t.Fatal("unexpected history changes on exact score")
			}
		})
	}
}

func TestV2HistFeedbackContWeight3(t *testing.T) {
	old := v2ContWeight3
	t.Cleanup(func() { v2ContWeight3 = old })
	pos, _ := newProbcutContractStateForFEN(t, "4k3/8/8/8/8/8/8/4K1N1 w - - 0 1", 2)
	move := adapterLegalMove(t, pos, "g1f3")
	const ply = 3
	s := new(v2State)
	cont := &s.hist.cont[WhitePawn][E4]
	s.fr(ply - 2).cont = cont
	for _, weight := range []int{0, 512, 1024} {
		v2ContWeight3 = weight
		clear(cont[:])
		s.updateCont(ply, move, 800)
		history := s.quietHistory(pos, ply)
		if got := cont[WhiteKnight][F3]; got != int16(800*weight/1024) {
			t.Errorf("weight %d: ply-3 update = %d", weight, got)
		}
		if got := history.score(0, WhiteKnight, G1, F3); got != 800*weight/1024*weight/1024 {
			t.Errorf("weight %d: ply-3 score = %d", weight, got)
		}
	}
}

func TestV2HistFeedbackRegistry(t *testing.T) {
	for _, tc := range []struct {
		name          string
		initial, high int
	}{
		{"V2_HistFeedback", 0, 1},
		{"V2_ContWeight3", 0, 1024},
		{"V2_HistMalusMul", 219, 1000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, param := range TunableSearchParams {
				if param.Name != tc.name {
					continue
				}
				if param.Def != tc.initial || *param.Ptr != tc.initial || param.Min != 0 || param.Max != tc.high {
					t.Fatalf("unexpected registry definition: %+v", param)
				}
				return
			}
			t.Fatal("missing tunable")
		})
	}
}
