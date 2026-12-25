package engine

import (
	"strings"
	"testing"
)

func TestV2QuietSEESafeSquaresUCI(t *testing.T) {
	const declaration = "option name V2_QuietSEESafeSquares type spin default 0 min 0 max 1"
	for _, mode := range []string{"", "0", "true", "1"} {
		t.Setenv("NGN_TUNABLES", mode)
		if got := strings.Contains(runUCI(t, "uci\nquit\n"), declaration); got != (mode == "1") {
			t.Fatalf("NGN_TUNABLES=%q: option advertised=%t", mode, got)
		}
	}
}

func TestV2QuietSEESafeSquares(t *testing.T) {
	setSearchOptionForTest(t, &v2QuietSEESafeSquares, 1)
	for _, tc := range []struct {
		name, fen, guardedMove string
		origin, destination    bool
	}{
		{"rook x-ray", "r6k/8/8/8/8/R7/8/4K3 w - - 0 1", "a3a2", true, false},
		{"bishop x-ray", "4k3/8/8/8/5b2/4B3/8/6K1 w - - 0 1", "e3d2", true, false},
		{"black against knight", "4k3/4r3/8/5N2/8/8/8/4K3 b - - 0 1", "e7h7", true, false},
		{"knight attacks destination", "4k3/8/8/5n2/8/8/4R3/4K3 w - - 0 1", "e2e3", false, true},
		{"castle", "4k3/8/8/8/8/8/8/4K2R w K - 0 1", "e1g1", false, false},
		{"promotion", "4k3/P7/8/8/8/8/8/4K3 w - - 0 1", "a7a8q", false, false},
		{"capture", "4k3/8/8/8/8/8/p3R3/4K3 w - - 0 1", "e2a2", false, false},
		{"en passant", "4k3/8/8/3pP3/8/8/8/4K3 w - d6 0 1", "e5d6", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pos, err := ParseFEN(tc.fen)
			if err != nil {
				t.Fatal(err)
			}
			m := adapterLegalMove(t, pos, tc.guardedMove)
			var state v2State
			var picker v2Picker
			var diag s2Diag
			legal := GenerateLegalMoves(pos)
			for _, move := range legal {
				if picker.skipQuietSEE(move, 0, &diag, 1) || picker.haveThreat {
					t.Fatalf("%s: unbuilt map did not fall through", move.ToString())
				}
			}
			state.ensureThreats(&picker, pos)
			if (picker.threats&SquareMask[m.Source()] != 0) != tc.origin ||
				(picker.threats&SquareMask[m.Destination()] != 0) != tc.destination || picker.skipQuietSEE(m, 0, &diag, 1) {
				t.Fatalf("%s: wrong attack map or guarded move eligible", tc.guardedMove)
			}
			if tc.name == "rook x-ray" || tc.name == "bishop x-ray" {
				if seeGe(pos, m, 0) {
					t.Fatalf("%s: SEE failed to find the exposed slider", tc.guardedMove)
				}
			}
			skips := 0
			for _, move := range legal {
				for _, threshold := range []int{-100, -1, 0, 1} {
					if picker.skipQuietSEE(move, threshold, &diag, 1) {
						if threshold > 0 || !seeGe(pos, move, threshold) {
							t.Errorf("%s at %d: unsafe SEE skip", move.ToString(), threshold)
						}
						skips++
					}
				}
			}
			if skips == 0 {
				t.Fatal("fixture never exercised the fast path")
			}
		})
	}
}

func TestV2QuietSEESafeSquaresExcludedReentry(t *testing.T) {
	const fen = "r6k/8/8/8/8/R7/8/4K3 w - - 0 1"
	const ply, depth = 1, 3
	var control int
	for option := 0; option <= 1; option++ {
		setSearchOptionForTest(t, &v2QuietSEESafeSquares, option)
		pos, info := newProbcutContractStateForFEN(t, fen, depth)
		state := info.history.v2state()
		state.prepare(info)
		frame := state.fr(ply)
		frame.excluded = adapterLegalMove(t, pos, "a3a2")
		outer, inner := &state.pickers[0], &state.pickers[1]
		state.ensureThreats(outer, pos)
		saved := *outer
		// Seed a stale map in the recycled slot used by the same-ply search.
		inner.haveThreat, inner.threats = true, 0
		state.top = 1
		score := state.search(pos, info, depth, ply, -10000, 10000, false)
		if *outer != saved || state.top != 1 || !inner.haveThreat || inner.threats != outer.threats {
			t.Fatal("excluded re-entry did not rebuild its own map and preserve the outer picker")
		}
		if option == 0 {
			control = score
		} else if score != control {
			t.Fatalf("excluded re-entry score=%d, option-off score=%d", score, control)
		}
	}
}
