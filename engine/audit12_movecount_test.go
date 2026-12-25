package engine

import "testing"

// The clock spends less per move early in a game. A GUI that sends every position
// as a bare FEN has no move list, so the engine's own count is all the clock has:
// it must survive a position without moves, and ucinewgame must reset it.
func TestAudit12ClockMoveCountSurvivesBarePosition(t *testing.T) {
	e := NewUCIEngine()
	w := &audit12Writer{}
	audit12Do(t, e, w, "position startpos moves e2e4 e7e5")
	audit12Do(t, e, w, "position fen 4k3/8/8/8/8/8/4P3/4K3 w - - 0 1")
	if e.movesPlayed != 2 {
		t.Errorf("%d moves counted after a position without moves, want 2", e.movesPlayed)
	}
	audit12Do(t, e, w, "position startpos moves e2e4")
	if e.movesPlayed != 1 {
		t.Errorf("%d moves counted after one move from the start, want 1", e.movesPlayed)
	}
	audit12Do(t, e, w, "ucinewgame")
	if e.movesPlayed != 0 {
		t.Errorf("%d moves counted after ucinewgame, want 0", e.movesPlayed)
	}
}
