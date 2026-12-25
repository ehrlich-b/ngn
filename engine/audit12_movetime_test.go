package engine

import (
	"testing"
	"time"
)

func TestAudit12MoveTimeBudgetIsMonotonic(t *testing.T) {
	for _, overhead := range []int{0, 30, 100, 1000, 5000} {
		previous := time.Duration(-1)
		for movetime := 0; movetime <= 12000; movetime++ {
			tm := newTimeManager(func() time.Time { return time.Unix(0, 0) })
			if err := tm.SetMoveOverhead(overhead); err != nil {
				t.Fatal(err)
			}
			params := parseSearchParams([]string{"movetime", audit12Itoa(movetime)})
			tm.SetTimeControlAt(params, true, time.Unix(0, 0))
			got := tm.allocatedTime
			if got < previous || got > time.Duration(movetime)*time.Millisecond {
				t.Fatalf("overhead %d: movetime %d gives %v after %v", overhead, movetime, got, previous)
			}
			previous = got
		}
	}
}
