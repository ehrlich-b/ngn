package engine

import (
	"testing"
	"time"
)

const audit12MateInOne = "position fen 6k1/5ppp/8/8/8/8/8/R5K1 w - - 0 1"

// With the clock already spent, NGN still has to look at the position before it moves.
func TestAudit12NoUnsearchedMoveOnASpentClock(t *testing.T) {
	for _, threads := range []string{"1", "2"} {
		for _, command := range []string{
			"go wtime 0 btime 0", "go wtime 1 btime 1", "go wtime 50 btime 50", "go wtime 100 btime 100 winc 1000 binc 1000",
			"go wtime 100 btime 100 movestogo 1", "go wtime -50 btime 1000", "go movetime 0", "go movetime 1",
		} {
			e := NewUCIEngine()
			// Every read of the clock is 10 ms later than the one before.
			now := time.Unix(1000, 0)
			var ticks = make(chan time.Time, 1)
			ticks <- now
			e.now = func() time.Time {
				at := <-ticks
				ticks <- at.Add(10 * time.Millisecond)
				return at
			}
			w := &audit12Writer{}
			audit12Do(t, e, w, "setoption name Threads value "+threads)
			audit12Do(t, e, w, audit12MateInOne)
			audit12Do(t, e, w, command)
			audit12Idle(t, e)
			if moves := audit12Bestmoves(w); len(moves) != 1 || moves[0] != "a1a8" {
				t.Errorf("Threads %s, %s: bestmove %v, want the mate a1a8", threads, command, moves)
			}
		}
	}
}
