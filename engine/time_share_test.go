package engine

import (
	"testing"
	"time"
)

func TestMoveShare(t *testing.T) {
	defer func(old int) { tmMoveShare = old }(tmMoveShare)
	plan := func(share, bank, mtg, inc int) (soft, hard time.Duration) {
		tmMoveShare = share
		tm := NewTimeManager()
		tm.SetTimeControl(SearchParams{WhiteTime: bank, WhiteInc: inc, MovesToGo: mtg}, true)
		return tm.softTime, tm.hardTime
	}
	for _, bank := range []int{1, 50, 300, 1000, 10000, 450000, 900000} {
		for mtg := 1; mtg <= 60; mtg++ {
			even, _ := plan(100, bank, mtg, 0)
			for _, share := range []int{100, 125, 150, 200, 300} {
				soft, hard := plan(share, bank, mtg, 0)
				if soft < even || soft > hard {
					t.Fatalf("share %d, bank %d, %d moves: soft %v, even %v, hard %v", share, bank, mtg, soft, even, hard)
				}
				if limit := time.Duration(bank) * time.Millisecond; hard > limit {
					t.Fatalf("share %d, bank %d, %d moves: hard %v is over the bank", share, bank, mtg, hard)
				}
				if usable := time.Duration(bank-150) * time.Millisecond; mtg > 3 && usable > 100*time.Millisecond && soft > usable*3/10+1 {
					t.Fatalf("share %d, bank %d, %d moves: soft %v is over 30%% of the bank", share, bank, mtg, soft)
				}
			}
		}
	}
	even, _ := plan(100, 450000, 40, 0)
	if soft, _ := plan(150, 450000, 40, 0); soft < even*149/100 || soft > even*151/100 {
		t.Fatalf("150%% of %v is %v", even, soft)
	}
	// Without movestogo the option changes nothing.
	a, b := plan(100, 60000, 0, 500)
	if c, d := plan(200, 60000, 0, 500); a != c || b != d {
		t.Fatalf("sudden death changed: %v %v against %v %v", c, d, a, b)
	}
}
