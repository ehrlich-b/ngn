package engine

import (
	"strings"
	"testing"
	"time"
)

// A zero or negative clock, or movetime 0, only shortens a search when it is the
// only limit. GUIs fill unused fields with zero.
func TestAudit12ZeroFieldIsNotSentBesideAnotherLimit(t *testing.T) {
	for _, command := range []string{
		"go depth 6 wtime 0 btime 0",
		"go depth 6 movetime 0",
		"go nodes 20000 movetime 0",
		"go movetime 2000 wtime 0 btime 0 winc 0 binc 0",
		"go wtime 60000 btime 60000 movetime 0",
		"go wtime 60000 btime 60000 winc 600 binc 600 movetime 0 depth 0 nodes 0",
		"go mate 3 wtime 0 btime 0",
		"go depth 6 wtime 0 btime 5000",
		"go nodes 20000 wtime 0 btime 5000",
	} {
		e := NewUCIEngine()
		w := &audit12Writer{}
		audit12Do(t, e, w, "uci")
		audit12Do(t, e, w, "isready")
		audit12Do(t, e, w, "position startpos")
		audit12Do(t, e, w, command)
		if strings.Contains(command, "nodes 20000") {
			audit12Idle(t, e)
		}
		deadline := time.Now().Add(60 * time.Second)
		for w.count("bestmove ") == 0 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if !strings.Contains(w.String(), " depth 6 ") {
			t.Errorf("%s: the zero shortened the search:\n%s", command, w.String())
		}
		audit12Do(t, e, w, "stop")
		audit12Idle(t, e)
	}
}

func TestAudit12InfiniteWithZerosWaitsForStop(t *testing.T) {
	for _, command := range []string{"go infinite wtime 0 btime 0", "go infinite movetime 0"} {
		e := NewUCIEngine()
		w := &audit12Writer{}
		audit12Do(t, e, w, "position startpos")
		audit12Do(t, e, w, command)
		time.Sleep(500 * time.Millisecond)
		if n := w.count("bestmove "); n != 0 {
			t.Errorf("%s: answered without stop", command)
		}
		audit12Do(t, e, w, "stop")
		audit12Idle(t, e)
		if n := w.count("bestmove "); n != 1 {
			t.Errorf("%s: %d bestmoves after stop", command, n)
		}
	}
}
