package engine

import (
	"reflect"
	"testing"
)

func TestSearchMakeMove(t *testing.T) {
	for _, fen := range []string{
		"k3r3/8/8/3pP3/8/8/8/4K3 w - d6 15 1",
		"r3k2r/Pppp1ppp/1b3nbN/nP6/BBP1P3/q4N2/Pp1P2PP/R2Q1RK1 w kq - 0 1",
		"r3k2r/8/8/8/8/8/8/R3K2R b KQkq - 23 1",
	} {
		for _, cold := range []bool{false, true} {
			root, err := ParseFEN(fen)
			if err != nil {
				t.Fatal(err)
			}
			if cold {
				root.hash = 0
				root.ClearTag(enPassantHash)
			}
			for _, move := range GenerateMoves(root) {
				if move.IsCastle() && !isLegalCastle(root, move) {
					continue
				}
				base, search := root.Copy(), root.Copy()
				ep, tag, clock, _ := base.MakeMove(move)
				wantLegal := !isInCheck(base, move.MovingPiece().Color())
				gotEP, gotTag, gotClock, legal := search.makeSearchMove(move)
				if legal != wantLegal {
					t.Fatalf("%s %v (cold=%v): legal=%v, want %v", fen, move, cold, legal, wantLegal)
				}
				if !legal {
					if !reflect.DeepEqual(search, root) {
						t.Fatalf("%s %v (cold=%v): illegal move changed parent", fen, move, cold)
					}
					continue
				}
				if ep != gotEP || tag != gotTag || clock != gotClock || !reflect.DeepEqual(search, base) {
					t.Fatalf("%s %v (cold=%v): make state differs", fen, move, cold)
				}
				base.UnMakeMove(move, tag, ep, clock)
				search.UnMakeMove(move, gotTag, gotEP, gotClock)
				if !reflect.DeepEqual(search, base) {
					t.Fatalf("%s %v (cold=%v): unmake state differs", fen, move, cold)
				}
			}
		}
	}
}
