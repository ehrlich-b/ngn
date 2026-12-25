package engine

import (
	"strings"
	"testing"
)

// A FEN the engine accepts must replace the position; one it refuses must be reported without debug mode.
func TestAudit12FENWithoutCountersOrOutOfRange(t *testing.T) {
	const board = "6k1/5ppp/8/8/8/8/8/R5K1 w - -"
	for _, tail := range []string{"", " 0", " 300 80", " - -", " 0 1", " moves a1a2", " 0 moves a1a2"} {
		e := NewUCIEngine()
		w := &audit12Writer{}
		audit12Do(t, e, w, "position fen "+board+tail)
		if got := GenerateFEN(e.position); !strings.HasPrefix(got, "6k1/5ppp/") {
			t.Errorf("position fen %s%s kept the old position %s\n%s", board, tail, got, w.String())
		}
	}
	for _, bad := range []string{"position fen hello", "position fen x x x x x x", "position fen", "position nonsense",
		"position fen 6k1/5ppp/8/8/8/8/8/R5K1 w - e9 0 1"} {
		e := NewUCIEngine()
		w := &audit12Writer{}
		audit12Do(t, e, w, "position startpos moves e2e4")
		want := GenerateFEN(e.position)
		audit12Do(t, e, w, bad)
		if got := GenerateFEN(e.position); got != want {
			t.Errorf("%q changed the position to %s", bad, got)
		}
		if !strings.Contains(w.String(), "info string error position") {
			t.Errorf("%q was ignored without a word: %q", bad, w.String())
		}
	}
}
