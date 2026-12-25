package engine

import (
	"strings"
	"testing"
)

// A game of 16,000 plies is one line of 80 KB.
func TestAudit12LongInputLine(t *testing.T) {
	long := "position startpos moves " + strings.Repeat("g1f3 g8f6 f3g1 f6g8 ", 4000)
	e := NewUCIEngine()
	w := &audit12Writer{}
	e.Run(strings.NewReader(long+"\nisready\nquit\n"), w)
	if !strings.Contains(w.String(), "readyok") {
		t.Fatalf("the engine stopped reading at a %d byte line: %q", len(long), w.String())
	}
}
