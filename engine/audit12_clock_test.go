package engine

import (
	"fmt"
	"testing"
	"time"
)

// Whatever the clock says, no budget may exceed the time left less Move Overhead.
func TestAudit12ClockBudgetsStayInsideTheBank(t *testing.T) {
	start := time.Unix(0, 0)
	positions := []*Position{newUCIStartingPosition()}
	for _, fen := range []string{"r1bq1rk1/pp2bppp/2n2n2/3p4/3P4/2NB1N2/PP3PPP/R1BQ1RK1 w - - 0 10", "8/5k2/8/8/8/8/4R3/4K3 w - - 0 60"} {
		pos, err := ParseFEN(fen)
		if err != nil {
			t.Fatal(err)
		}
		positions = append(positions, pos)
	}
	failures, cases := 0, 0
	for _, left := range []int{0, 1, 2, 3, 5, 10, 20, 50, 99, 100, 101, 102, 105, 110, 150, 199, 200, 201, 205, 210, 300, 500, 1000, 5000, 60000, 600000, 2400000, 1 << 30} {
		for _, inc := range []int{0, 10, 100, 1000, 10000, 1 << 30} {
			for _, mtg := range []int{0, 1, 2, 10, 40, 1000} {
				for _, overhead := range []int{0, 30, 100, 1000, 5000} {
					for _, plies := range []int{0, 2, 40, 78, 79, 80, 200, 1000} {
						for pi, pos := range positions {
							for _, white := range []bool{true, false} {
								cases++
								tm := newUCITimeManager()
								tm.now = func() time.Time { return start }
								if err := tm.SetMoveOverhead(overhead); err != nil {
									t.Fatal(err)
								}
								params := SearchParams{WhiteTime: left, BlackTime: left, WhiteInc: inc, BlackInc: inc, MovesToGo: mtg}
								tm.SetTimeControlAt(params, white, start)
								tm.UpdateGameState(plies, 0, 0, pos)
								tm.computeTournamentLimits()
								limit := time.Duration(max(0, left-overhead)) * time.Millisecond
								check := func(when string) {
									for name, got := range map[string]time.Duration{"soft": tm.softTime, "hard": tm.hardTime, "tournamentSoft": tm.tournamentSoftTime(), "allocated": tm.allocatedTime} {
										if got > limit || got < 0 {
											failures++
											if failures <= 8 {
												t.Errorf("%s: left %d inc %d movestogo %d overhead %d plies %d position %d: %s %v outside [0, %v]", when, left, inc, mtg, overhead, plies, pi, name, got, limit)
											}
										}
									}
								}
								check("start")
								for i := 0; i < 8; i++ {
									tm.ReportCompletedIteration(i%3 == 0, i%2 == 0, 0.05*float64(i), 100-60*i)
									check(fmt.Sprintf("iteration %d", i))
								}
							}
						}
					}
				}
			}
		}
	}
	if failures > 0 {
		t.Errorf("%d of the budgets checked over %d clocks are outside the bank", failures, cases)
	}
	t.Logf("%d clocks checked", cases)
}
