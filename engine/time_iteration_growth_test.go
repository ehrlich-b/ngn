package engine

import (
	"math"
	"testing"
	"time"
)

func TestTMIterationGrowthModes(t *testing.T) {
	t.Run("off", func(t *testing.T) {
		setTimeManagementOption(t, "TMIterationGrowth", 0)
		checkIterationGrowthClock(t, false)
	})
	t.Run("on", func(t *testing.T) {
		setTimeManagementOption(t, "TMIterationGrowth", 1)
		checkIterationGrowthClock(t, true)
	})
}

func TestTMIterationGrowthForecast(t *testing.T) {
	for _, tc := range []struct{ last, previous, want uint64 }{
		{20, 10, 40}, {30, 10, 60}, {15, 10, 22},
		{math.MaxInt64, math.MaxInt64 - 1, math.MaxInt64 + 1},
		{math.MaxInt64, 1, math.MaxUint64 - 1},
	} {
		if got := iterationGrowthForecast(tc.last, tc.previous); got != tc.want {
			t.Errorf("forecast(%d, %d) = %d, want %d", tc.last, tc.previous, got, tc.want)
		}
	}
}

func TestTMIterationGrowthProjectionPercentage(t *testing.T) {
	setTimeManagementOption(t, "TMIterationGrowth", 1)
	const ms = time.Millisecond
	now := time.Unix(1, 0)
	tm := newTimeManager(func() time.Time { return now })
	tm.SetTimeControl(SearchParams{WhiteTime: 10000, MovesToGo: 40}, true)
	tm.NewIteration()
	now = now.Add(10 * ms)
	tm.ReportCompletedIteration(false, true, 0.5)
	tm.NewIteration()
	now = now.Add(20 * ms)
	tm.ReportCompletedIteration(false, true, 0.5)
	tm.NewIteration()
	setTimeManagementOption(t, "TMSoftMinPct", 100)
	setTimeManagementOption(t, "TMSoftMaxPct", 100)
	tm.softTime, tm.hardTime = 60*ms, 130*ms
	setTimeManagementOption(t, "TMSoftProjPct", 75)
	if tm.checkSearchTime(3, timeCheckIterationAdmission, true) {
		t.Fatal("75% of 40 ms fits exactly in the remaining 30 ms")
	}
	setTimeManagementOption(t, "TMSoftProjPct", 76)
	if !tm.checkSearchTime(3, timeCheckIterationAdmission, true) {
		t.Fatal("76% of 40 ms exceeds the remaining 30 ms")
	}
}
