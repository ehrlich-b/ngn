package engine

import (
	"strings"
	"testing"
)

// The halfmove clock is a uint8 that every quiet move increments, so a clamp at
// its top wraps to zero and a long-drawn position is searched as a win.
func TestAudit12HugeHalfmoveClockStaysDrawn(t *testing.T) {
	for _, clock := range []string{"254", "255", "300", "99999999999999999999"} {
		e := NewUCIEngine()
		w := &audit12Writer{}
		audit12Do(t, e, w, "position fen 4k3/8/8/8/8/8/3R4/4K3 w - - "+clock+" 80 moves d2d3 e8e7")
		if got := e.position.HalfMoveClock; got < 100 {
			t.Errorf("halfmove clock %s: %d after two quiet moves, want at least 100", clock, got)
		}
	}
}

// A GUI may fill unused fields with zero. Beside a depth or node limit those
// zeros are not a clock, so the named limit is still searched.
func TestAudit12ZeroClockDoesNotOverrideAnotherLimit(t *testing.T) {
	for command, depth := range map[string]string{
		"go depth 6 wtime 0 btime 0": " depth 6 ", "go depth 6 movetime 0": " depth 6 ",
		"go nodes 20000 movetime 0": " depth 6 ", "go nodes 20000 wtime 0 btime 0 winc 0 binc 0": " depth 6 ",
	} {
		e := NewUCIEngine()
		w := &audit12Writer{}
		audit12Do(t, e, w, "position startpos")
		audit12Do(t, e, w, command)
		audit12Idle(t, e)
		if !strings.Contains(w.String(), depth) {
			t.Errorf("%s: never reached%sof the limit given:\n%s", command, depth, w.String())
		}
	}
}
