package engine

import "testing"

func TestV2DirectMainHistory(t *testing.T) {
	pos, err := ParseFEN("4k3/8/8/8/3p4/8/4R3/4K3 w - - 0 1")
	if err != nil {
		t.Fatal(err)
	}

	var s v2State
	var p v2Picker
	for _, tc := range []struct {
		move string
		want int
	}{
		{"e2e4", 0},
		{"e2e3", 2},
	} {
		m, err := ParseAlgebraicMove(tc.move, pos)
		if err != nil {
			t.Fatal(err)
		}
		want := &s.hist.main[White][m.Source()][m.Destination()][tc.want]
		if got := s.mainEntryDirect(pos, White, m); got != want {
			t.Fatalf("%s: direct lookup selected the wrong history entry", tc.move)
		}
		s.updateQuiet(&p, pos, 0, m, 50)
		if p.haveThreat || *want != 50 {
			t.Fatalf("%s: update built threats or wrote the wrong history entry", tc.move)
		}
	}
}
