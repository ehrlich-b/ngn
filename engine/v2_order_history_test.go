package engine

import (
	"fmt"
	"testing"
)

func TestV2Cont6Lookup(t *testing.T) {
	setSearchOptionForTest(t, &v2ContWeight6, 256)
	s := new(v2State)
	pos := newUCIStartingPosition()
	for ply := 0; ply <= v2MaxPly; ply++ {
		var want *v2ContTable
		if ply >= 5 {
			want = &s.hist.cont[WhiteKnight][ply%64]
			s.fr(ply - 5).cont = want
		}
		if got := s.quietHistory(pos, ply).cont6; got != want {
			t.Fatalf("ply %d: 6-ply history points to %p, want %p", ply, got, want)
		}
	}
}

func TestV2QuietCutoffHistory(t *testing.T) {
	pos := newUCIStartingPosition()
	move, err := ParseUCIMove(pos, "g1f3")
	if err != nil {
		t.Fatal(err)
	}
	pc, from, to := move.MovingPiece(), move.Source(), move.Destination()
	for _, tc := range []struct {
		name   string
		option *int
		value  int
		ply    int
	}{
		{"low ply", &v2LowPlyWeight, 2048, 3},
		{"low ply past limit", &v2LowPlyWeight, 2048, 4},
		{"continuation 6", &v2ContWeight6, 256, 6},
	} {
		for _, value := range []int{0, tc.value} {
			t.Run(fmt.Sprintf("%s/%d", tc.name, value), func(t *testing.T) {
				setSearchOptionForTest(t, tc.option, value)
				s := new(v2State)
				con := &s.hist.cont[BlackKnight][to]
				if tc.ply >= 6 {
					s.fr(tc.ply - 5).cont = con
				}
				hash := pos.Hash()
				info := &SearchInfo{tt: NewCache(1)}
				const depth, beta = 4, 100
				info.tt.Set(hash, move, scoreToTT(beta, tc.ply), depth, LowerBound, false)
				p := &v2Picker{}
				if score := s.node(pos, info, s.fr(tc.ply), p, hash, depth, tc.ply, beta-1, beta, false, false, false, 0); score != beta {
					t.Fatalf("TT cutoff score = %d, want %d", score, beta)
				}
				h := s.quietHistory(pos, tc.ply)
				enabled := h.score(p.threats, pc, from, to)
				h.lowPly, h.cont6 = nil, nil
				baseline := h.score(p.threats, pc, from, to)
				bonus := v2HistBonus(depth)
				if baseline != bonus+bonus/2 {
					t.Fatalf("legacy history score = %d, want main and pawn history from the cutoff", baseline)
				}
				want := value * bonus / 1024
				if tc.ply == v2LowPlyCount {
					want = 0
				}
				if enabled-baseline != want {
					t.Fatalf("option's score contribution = %d, want %d", enabled-baseline, want)
				}
				if tc.ply < v2LowPlyCount {
					wantEntry := int16(0)
					if value != 0 {
						wantEntry = int16(bonus)
					}
					if got := s.hist.lowPly[tc.ply][from][to]; got != wantEntry {
						t.Fatalf("low-ply cutoff entry = %d, want %d", got, wantEntry)
					}
				}
				if tc.ply >= 6 {
					wantEntry := int16(0)
					if value != 0 {
						wantEntry = int16(bonus)
					}
					if got := con[pc][to]; got != wantEntry {
						t.Fatalf("6-ply cutoff entry = %d, want %d", got, wantEntry)
					}
					s.updateCont(tc.ply, move, -bonus)
					if value != 0 {
						wantEntry = -int16(bonus * bonus / v2HistLimit)
					}
					if got := con[pc][to]; got != wantEntry {
						t.Fatalf("6-ply continuation entry after malus = %d, want %d", got, wantEntry)
					}
				}
			})
		}
	}
}

func TestV2LowPlyHistoryLifecycle(t *testing.T) {
	for _, weight := range []int{0, 2048} {
		t.Run(fmt.Sprint(weight), func(t *testing.T) {
			setSearchOptionForTest(t, &v2LowPlyWeight, weight)
			s := new(v2State)
			s.hist.lowPly[0][0][1] = 513
			s.hist.lowPly[3][63][62] = -513
			s.prepare(&SearchInfo{history: new(workerHistory)})
			want := int16(513)
			if weight != 0 {
				want /= 2
			}
			if got, last := s.hist.lowPly[0][0][1], s.hist.lowPly[3][63][62]; got != want || last != -want {
				t.Fatalf("prepared history = %d, %d, want %d, %d", got, last, want, -want)
			}
			s.clear()
			if s.hist.lowPly != [v2LowPlyCount]v2LowPlyTable{} {
				t.Fatal("clear retained low-ply history")
			}
		})
	}
}

func TestV2ClearKillers(t *testing.T) {
	pos := newUCIStartingPosition()
	move, err := ParseUCIMove(pos, "g1f3")
	if err != nil {
		t.Fatal(err)
	}
	const ply, depth, beta = 2, 4, 100
	for _, enabled := range []int{0, 1} {
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			setSearchOptionForTest(t, &v2ClearKillers, enabled)
			s := new(v2State)
			info := &SearchInfo{history: new(workerHistory), tt: NewCache(1)}
			want := move
			if enabled != 0 {
				want = EmptyMove
			}
			s.fr(ply).killerStore = move
			s.prepare(info)
			if got := s.fr(ply).killerStore; got != want {
				t.Errorf("prepare: killer = %v, want %v", got, want)
			}
			s.fr(ply).killerStore = move
			s.clear()
			if got := s.fr(ply).killerStore; got != want {
				t.Errorf("clear: killer = %v, want %v", got, want)
			}
			s.fr(ply).killerStore = move
			s.fr(ply + 1).killerStore = move
			s.fr(ply + 2).killerStore = move
			hash := pos.Hash()
			info.tt.Set(hash, move, scoreToTT(beta, ply), depth, LowerBound, false)
			s.node(pos, info, s.fr(ply), &v2Picker{}, hash, depth, ply, beta-1, beta, false, false, false, 0)
			if got := s.fr(ply + 2).killerStore; got != want {
				t.Errorf("node start: grandchild killer = %v, want %v", got, want)
			}
			if s.fr(ply).killerStore != move || s.fr(ply+1).killerStore != move {
				t.Error("node start changed this ply's or the child's killer")
			}
		})
	}
}
