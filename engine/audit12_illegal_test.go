package engine

import (
	"strings"
	"testing"
)

func TestAudit12IllegalMoveIsReported(t *testing.T) {
	for _, command := range []string{"position startpos moves e2e4 e7e5 e1e3 g8f6", "position startpos moves e2e4 e7e5 xyz",
		"position startpos moves e2e4 e7e5 0000"} {
		e := NewUCIEngine()
		w := &audit12Writer{}
		audit12Do(t, e, w, command)
		if !strings.Contains(w.String(), "info string error position") {
			t.Errorf("%q stopped without a word: %q", command, w.String())
		}
		if got := GenerateFEN(e.position); !strings.HasPrefix(got, "rnbqkbnr/pppp1ppp/8/4p3/4P3/") {
			t.Errorf("%q: want the position after the legal prefix, got %s", command, got)
		}
	}
}
