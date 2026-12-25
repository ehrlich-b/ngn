package engine

import (
	"io"
	"strings"
	"testing"
)

// A FEN may leave out its two move counters. The base drops such a command without a word and searches the old position.
// (GenerateFEN always writes move number 1.)
func TestBurnShortFENIsAccepted(t *testing.T) {
	uci := NewUCIEngine()
	uci.handlePosition(strings.Fields("startpos moves e2e4"), io.Discard)
	uci.handlePosition(strings.Fields("fen 4k3/8/8/8/8/8/4P3/4K3 w - - moves e2e4 e8d7"), io.Discard)
	if got, want := GenerateFEN(uci.position), "8/3k4/8/8/4P3/8/8/4K3 w - - 1 1"; got != want {
		t.Errorf("position is %s, want %s", got, want)
	}
}

// A position given without moves has no last move. The base keeps the one from the position before it, which then
// steers move ordering at the root.
func TestBurnPositionWithoutMovesForgetsLastMove(t *testing.T) {
	uci := NewUCIEngine()
	uci.handlePosition(strings.Fields("startpos moves e2e4"), io.Discard)
	uci.handlePosition(strings.Fields("fen 4k3/8/8/8/8/8/4P3/4K3 w - - 0 1"), io.Discard)
	if last := uci.searcher.GetLastMovePlayed(); last != EmptyMove {
		t.Errorf("kept last move %s from the position before", last.ToString())
	}
}

// The clock spends less on a move early in the game. A GUI that sends every position as a bare FEN has no move list, so
// the engine's own count is all the clock has: it must grow with each search and survive the next position.
func TestPositionWithoutMovesKeepsMoveCountForClock(t *testing.T) {
	uci := NewUCIEngine()
	uci.handlePosition(strings.Fields("startpos moves e2e4 e7e5"), io.Discard)
	uci.handlePosition(strings.Fields("fen 4k3/8/8/8/8/8/4P3/4K3 w - - 0 1"), io.Discard)
	if uci.movesPlayed != 2 {
		t.Errorf("%d moves played after a position without moves, want 2", uci.movesPlayed)
	}
	uci.handlePosition(strings.Fields("startpos moves e2e4"), io.Discard)
	if uci.movesPlayed != 1 {
		t.Errorf("%d moves played after one move from the start, want 1", uci.movesPlayed)
	}
	uci.handleNewGame(io.Discard)
	if uci.movesPlayed != 0 {
		t.Errorf("%d moves played after ucinewgame, want 0", uci.movesPlayed)
	}
}
