package engine

import "testing"

// The picker must yield a playable TT move first, whatever kind of move it is.
func TestV2TTSpecialMoveComesFirst(t *testing.T) {
	setOption(t, "V2_TTSpecial")
	for _, tc := range []struct{ fen, move string }{
		{"r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1", "e1g1"},
		{"r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R b KQkq - 0 1", "e8c8"},
		{"rnbqkbnr/ppp1pppp/8/3p4/4P3/8/PPPP1PPP/RNBQKBNR w KQkq - 0 2", "d2d4"},
		{"rnbqkbnr/pppp1ppp/8/4p3/3P4/8/PPP1PPPP/RNBQKBNR b KQkq - 0 2", "d7d5"},
		{"1n2k3/P7/8/8/8/8/8/4K3 w - - 0 1", "a7a8n"},
		{"1n2k3/P7/8/8/8/8/8/4K3 w - - 0 1", "a7b8r"},
		{"4k3/3p4/8/3Pp3/8/2N5/8/4K3 w - e6 0 2", "d5e6"},
	} {
		pos, info := newProbcutContractStateForFEN(t, tc.fen, 4)
		s := info.history.v2state()
		s.prepare(info)
		move := adapterLegalMove(t, pos, tc.move)
		p := &s.pickers[0]
		s.pickerInit(p, s.fr(1), move)
		if got := s.next(p, pos, 1, false, &info.s2diag, 4, s2LMPSkips); got != move {
			t.Errorf("%s: TT move %s, but the picker began with %s", tc.fen, tc.move, got.ToString())
		}
		for n := 1; ; n++ {
			got := s.next(p, pos, 1, false, &info.s2diag, 4, s2LMPSkips)
			if got == EmptyMove {
				if want := len(GenerateMoves(pos)); n != want {
					t.Errorf("%s: picked %d of %d moves", tc.fen, n, want)
				}
				break
			}
			if got == move {
				t.Errorf("%s: %s picked twice", tc.fen, tc.move)
			}
		}
	}
}
