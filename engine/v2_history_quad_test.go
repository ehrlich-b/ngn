package engine

import (
	"math"
	"testing"
)

func TestV2HistoryQuadratic(t *testing.T) {
	type coefficients struct{ quad, mul, sub, cap int }
	bonus := coefficients{v2HistBonusQuad, v2HistBonusMul, v2HistBonusSub, v2HistBonusMax}
	malus := coefficients{v2HistMalusQuad, v2HistMalusMul, v2HistMalusSub, v2HistMalusMax}
	set := func(b, m coefficients) {
		v2HistBonusQuad, v2HistBonusMul, v2HistBonusSub, v2HistBonusMax = b.quad, b.mul, b.sub, b.cap
		v2HistMalusQuad, v2HistMalusMul, v2HistMalusSub, v2HistMalusMax = m.quad, m.mul, m.sub, m.cap
	}
	t.Cleanup(func() { set(bonus, malus) })

	for _, tc := range []struct {
		name         string
		bonus, malus coefficients
	}{
		{"defaults", coefficients{0, 190, 39, 1716}, coefficients{0, 219, 40, 1500}},
		{"Q1", coefficients{16, 90, 70, 2048}, coefficients{18, 105, 85, 1800}},
		{"Q2", coefficients{26, 40, 40, 2400}, coefficients{28, 45, 45, 2000}},
		{"Q3", coefficients{30, 0, 0, 2400}, coefficients{32, 0, 0, 2000}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "defaults" {
				if bonus != tc.bonus || malus != tc.malus {
					t.Fatalf("startup coefficients: bonus %+v, malus %+v", bonus, malus)
				}
			} else {
				set(tc.bonus, tc.malus)
			}
			for depth := -2; depth <= 12; depth++ {
				for _, step := range []struct {
					name string
					p    coefficients
					got  int
				}{
					{"bonus", tc.bonus, v2HistBonus(depth)},
					{"malus", tc.malus, v2HistMalus(depth)},
				} {
					p := step.p
					linear := p.mul*depth - p.sub
					want := min(linear+p.quad*(depth*depth), p.cap)
					if step.got != want {
						t.Errorf("%s at depth %d = %d, want %d", step.name, depth, step.got, want)
					}
					if tc.name == "defaults" && step.got != min(linear, p.cap) {
						t.Errorf("%s at depth %d differs from the old linear formula", step.name, depth)
					}
				}
			}
		})
	}

	t.Run("large depths", func(t *testing.T) {
		extreme := coefficients{1, 600, 400, 4000}
		set(extreme, extreme)
		for _, depth := range []int{math.MinInt, -1001, -1000, 1000, 1001, math.MaxInt} {
			if b, m := v2HistBonus(depth), v2HistMalus(depth); b != extreme.cap || m != extreme.cap {
				t.Errorf("history at depth %d: bonus %d, malus %d, want both capped at %d", depth, b, m, extreme.cap)
			}
		}
	})
}

func TestV2HistoryTunableBounds(t *testing.T) {
	oldBonusQuad, oldMalusQuad := v2HistBonusQuad, v2HistMalusQuad
	oldBonusMul, oldMalusMul := v2HistBonusMul, v2HistMalusMul
	t.Cleanup(func() {
		v2HistBonusQuad, v2HistMalusQuad = oldBonusQuad, oldMalusQuad
		v2HistBonusMul, v2HistMalusMul = oldBonusMul, oldMalusMul
	})
	for _, tc := range []struct {
		name      string
		quad, mul *int
	}{
		{"Bonus", &v2HistBonusQuad, &v2HistBonusMul},
		{"Malus", &v2HistMalusQuad, &v2HistMalusMul},
	} {
		prefix := "V2_Hist" + tc.name
		if !setTunableParam(prefix+"Quad", "100") || *tc.quad != 100 {
			t.Errorf("%sQuad rejected 100", prefix)
		}
		if !setTunableParam(prefix+"Quad", "101") || *tc.quad != 100 {
			t.Errorf("%sQuad did not clamp 101 to 100", prefix)
		}
		if !setTunableParam(prefix+"Mul", "0") || *tc.mul != 0 {
			t.Errorf("%sMul rejected 0", prefix)
		}
	}
}
