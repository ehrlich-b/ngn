package engine

import (
	"crypto/sha256"
	"fmt"
	"testing"
	"time"
)

func firstTournamentStop(tm *TimeManager, depth int) (time.Duration, searchTerminationReason) {
	low, high := time.Duration(0), tm.hardTime
	for low < high {
		mid := low + (high-low)/2
		if tm.tournamentStopReason(depth, mid) == searchTerminationNone {
			low = mid + 1
		} else {
			high = mid
		}
	}
	return low, tm.tournamentStopReason(depth, low)
}

func TestTimeManagementLegacyDefaults(t *testing.T) {
	// Keep the exact durations and decisions comparable to the 723df44f baseline.
	setTimeManagementOption(t, "TMCumulativeNodes", 0)
	hash := sha256.New()
	states := 0
	for _, clock := range []struct {
		bank, inc, overhead, played int
		phase                       GamePhase
	}{
		{60000, 0, 100, 0, Opening},
		{10000, 100, 100, 12, Opening},
		{120000, 1000, 100, 20, Middlegame},
		{25300, 125, 50, 35, Endgame},
		{2853, 0, 1000, 40, Endgame},
		{10000, 0, 0, 18, Middlegame},
		{151, 0, 50, 64, Endgame},
		{100, 200, 100, 82, Endgame},
		{17, 0, 100, 100, Endgame},
		{0, 100, 100, 100, Endgame},
	} {
		for moves := 0; moves <= 40; moves++ {
			for _, scoreTime := range []bool{false, true} {
				states++
				tm := NewTimeManager()
				if err := tm.SetMoveOverhead(clock.overhead); err != nil {
					t.Fatal(err)
				}
				tm.movesPlayed, tm.gamePhase = clock.played, clock.phase
				tm.scoreTime.enabled = scoreTime
				tm.SetTimeControl(SearchParams{WhiteTime: clock.bank, WhiteInc: clock.inc, MovesToGo: moves}, true)
				fmt.Fprintf(hash, "%d %d %d\n", tm.softTime, tm.hardTime, tm.GetAllocatedTime())
				for _, signal := range []struct {
					stable, drop int
					share        float64
					last         time.Duration
				}{
					{0, 0, 0, 0},
					{0, 10, 0.01, 800*time.Microsecond + 3},
					{0, 90, 0.1, 20*time.Millisecond + 1},
					{3, 15, 0.625, 75*time.Millisecond + 7},
					{10, 0, 1, 45*time.Millisecond + 9},
					{10, 0, 1, 0},
				} {
					tm.stableIters, tm.bestMoveNodeFraction, tm.lastIterationTime = signal.stable, signal.share, signal.last
					tm.scoreTime.loss = signal.drop
					for _, depth := range []int{0, 1, 6} {
						at, reason := firstTournamentStop(tm, depth)
						fmt.Fprintf(hash, "%d %s %s %s\n", at, reason,
							tm.tournamentStopReason(depth, max(0, at-1)),
							tm.tournamentStopReason(depth, tm.hardTime))
					}
				}
			}
		}
	}
	const baseline = "a0aac1192706d5a371c97aeb6851222fb930838e3689bd133825a98af186464f"
	if got := fmt.Sprintf("%x", hash.Sum(nil)); got != baseline {
		t.Fatalf("%d clock states: digest %s, want 723df44f digest %s", states, got, baseline)
	}
	t.Logf("%d clock states matched 723df44f digest %s", states, baseline)
}
