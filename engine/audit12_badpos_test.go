package engine

import (
	"slices"
	"strings"
	"testing"
)

// Positions that no game can reach are refused, and the next go answers for the position that was kept.
func TestAudit12ImpossiblePositionsAreRefused(t *testing.T) {
	bad := map[string]string{
		"no kings":                  "8/8/8/8/8/8/8/R7 w - - 0 1",
		"one king":                  "4k3/8/8/8/8/8/8/R7 w - - 0 1",
		"two kings a side":          "kk6/8/8/8/8/8/8/KK6 w - - 0 1",
		"side not to move in check": "4k3/4R3/8/8/8/8/8/4K3 w - - 0 1",
		"kings adjacent":            "8/8/8/3kK3/8/8/8/8 w - - 0 1",
		"pawns on the end ranks":    "P3k2P/8/8/8/8/8/8/p3K2p w - - 0 1",
		"47 pieces":                 "QQQQQQQQ/QQQQQQQQ/QQQQQQQQ/QQQQQQQQ/8/8/k7/7K w - - 0 1",
	}
	for name, fen := range bad {
		e := NewUCIEngine()
		w := &audit12Writer{}
		audit12Do(t, e, w, "position startpos moves e2e4")
		want := GenerateFEN(e.position)
		audit12Do(t, e, w, "position fen "+fen)
		if got := GenerateFEN(e.position); got != want {
			t.Errorf("%s was accepted: %s", name, got)
			continue
		}
		if !strings.Contains(w.String(), "info string error position") {
			t.Errorf("%s was ignored without a word", name)
		}
	}
}

// Castling rights with no king or rook at home are dropped rather than played.
func TestAudit12ImpossibleCastlingRightsAreDropped(t *testing.T) {
	for _, fen := range []string{
		"4k3/8/8/8/8/8/8/4K3 w KQkq - 0 1",
		"r3k2r/8/8/8/8/8/8/R2K3R w KQkq - 0 1",
		"1nbqkbn1/8/8/8/8/8/8/1NBQKBN1 b KQkq - 0 1",
	} {
		e := NewUCIEngine()
		w := &audit12Writer{}
		audit12Do(t, e, w, "position fen "+fen)
		var moves []string
		for _, m := range GenerateLegalMoves(e.position) {
			moves = append(moves, m.ToString())
			piece := e.position.Board.PieceAt(m.Source())
			if piece.Type() == King && (int(m.Destination())-int(m.Source()) == 2 || int(m.Source())-int(m.Destination()) == 2) {
				for _, side := range []struct{ to, rook string }{{"g1", "h1"}, {"c1", "a1"}, {"g8", "h8"}, {"c8", "a8"}} {
					if m.Destination().Name() != side.to {
						continue
					}
					square, _ := ParseSquare(side.rook)
					if e.position.Board.PieceAt(square).Type() != Rook {
						t.Errorf("%s: castles %s with no rook on %s", fen, m.ToString(), side.rook)
					}
				}
			}
		}
		if strings.HasPrefix(fen, "r3k2r") && (slices.Contains(moves, "d1f1") || !strings.Contains(GenerateFEN(e.position), " kq ")) {
			t.Errorf("%s: white kept rights with its king on d1: %s", fen, GenerateFEN(e.position))
		}
	}
}
