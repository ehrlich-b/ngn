package engine

import (
	"testing"
	"time"
)

// A GUI may send the next go as soon as it has read bestmove.
func TestAudit12GoRightAfterBestMoveIsAnswered(t *testing.T) {
	e := NewUCIEngine()
	w := &audit12Writer{}
	second := make(chan struct{})
	w.hook = func() {
		go func() {
			defer close(second)
			e.handleCommand("go depth 1", w)
		}()
		time.Sleep(200 * time.Millisecond) // the first session has not been retired yet
	}
	audit12Do(t, e, w, "go depth 1")
	select {
	case <-second:
	case <-time.After(60 * time.Second):
		t.Fatal("second go did not return")
	}
	audit12Idle(t, e)
	if n := w.count("bestmove "); n != 2 {
		t.Fatalf("2 go commands, %d bestmove:\n%s", n, w.String())
	}
}

func TestAudit12GoDuringSearchAnswersBoth(t *testing.T) {
	e := NewUCIEngine()
	w := &audit12Writer{}
	audit12Do(t, e, w, "go infinite")
	audit12Do(t, e, w, "go depth 1")
	audit12Idle(t, e)
	if n := w.count("bestmove "); n != 2 {
		t.Fatalf("2 go commands, %d bestmove:\n%s", n, w.String())
	}
}

func TestAudit12CommandsDuringSearchKeepBestMove(t *testing.T) {
	for _, command := range []string{
		"position startpos moves e2e4", "setoption name Hash value 2", "setoption name Threads value 2",
		"setoption name MultiPV value 2", "setoption name Move Overhead value 50", "setoption name OwnBook value false",
		"setoption name SyzygyPath value <empty>", "setoption name UseNNUE value false",
		"ucinewgame", "getoption name Nothing", "eval",
	} {
		e := NewUCIEngine()
		w := &audit12Writer{}
		audit12Do(t, e, w, "go infinite")
		audit12Do(t, e, w, command)
		audit12Do(t, e, w, "stop")
		audit12Idle(t, e)
		if n := w.count("bestmove "); n != 1 {
			t.Errorf("go infinite, then %q: %d bestmove, want 1", command, n)
		}
	}
}
