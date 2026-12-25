package engine

import (
	"testing"
	"time"
)

// This test fixture is also run unchanged on the v060 parent.
func TestTMIterationGrowthLegacyClock(t *testing.T) {
	checkIterationGrowthClock(t, false)
}

func checkIterationGrowthClock(t *testing.T, growthEnabled bool) {
	t.Helper()
	const ms = time.Millisecond
	setTimeManagementOption(t, "TMSoftMinPct", 100)
	setTimeManagementOption(t, "TMSoftMaxPct", 100)
	setTimeManagementOption(t, "TMSoftProjPct", 100)
	for _, tc := range []struct {
		name                   string
		params                 SearchParams
		previous, last         time.Duration
		changed, failed, hard  bool
		site                   timeCheckSite
		wantLegacy, wantGrowth bool
	}{
		{name: "10ms then 20ms", previous: 10 * ms, last: 20 * ms, wantGrowth: true, site: timeCheckIterationAdmission},
		{name: "legacy soft stop", previous: 40 * ms, last: 40 * ms, wantLegacy: true, site: timeCheckIterationAdmission},
		{name: "equal", previous: 20 * ms, last: 20 * ms, site: timeCheckIterationAdmission},
		{name: "falling", previous: 25 * ms, last: 20 * ms, site: timeCheckIterationAdmission},
		{name: "last move", params: SearchParams{WhiteTime: 10000, MovesToGo: 1}, previous: 10 * ms, last: 20 * ms, site: timeCheckIterationAdmission},
		{name: "increment", params: SearchParams{WhiteTime: 10000, WhiteInc: 100}, previous: 10 * ms, last: 20 * ms, site: timeCheckIterationAdmission},
		{name: "sudden death", params: SearchParams{WhiteTime: 10000}, previous: 10 * ms, last: 20 * ms, site: timeCheckIterationAdmission},
		{name: "fixed depth", params: SearchParams{Depth: 12}, previous: 10 * ms, last: 20 * ms, site: timeCheckIterationAdmission},
		{name: "fixed nodes", params: parseSearchParams([]string{"nodes", "1000"}), previous: 10 * ms, last: 20 * ms, site: timeCheckIterationAdmission},
		{name: "changed move", previous: 10 * ms, last: 20 * ms, changed: true, site: timeCheckIterationAdmission},
		{name: "failed aspiration", previous: 10 * ms, last: 20 * ms, failed: true, site: timeCheckIterationAdmission},
		{name: "hard cutoff", previous: 10 * ms, last: 20 * ms, hard: true, wantLegacy: true, site: timeCheckIterationAdmission},
		{name: "zero previous", last: 20 * ms, site: timeCheckIterationAdmission},
		{name: "zero last", previous: 10 * ms, site: timeCheckIterationAdmission},
		{name: "mid-search", previous: 10 * ms, last: 20 * ms, site: timeCheckActiveSearch},
		{name: "hard only", previous: 10 * ms, last: 20 * ms, site: timeCheckHardOnly},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Unix(1, 0)
			tm := newTimeManager(func() time.Time { return now })
			params := tc.params
			if params.WhiteTime == 0 && params.Depth == 0 && params.Nodes == 0 {
				params = SearchParams{WhiteTime: 10000, MovesToGo: 40}
			}
			tm.SetTimeControl(params, true)
			tm.NewIteration()
			now = now.Add(tc.previous)
			tm.ReportCompletedIteration(false, true, 0.5)
			tm.NewIteration()
			now = now.Add(tc.last)
			tm.ReportCompletedIteration(tc.changed, !tc.failed, 0.5)
			tm.NewIteration()
			// Leave 30 ms of soft budget independently of stability and node effort.
			elapsed := now.Sub(tm.startTime)
			tm.softTime, tm.hardTime = elapsed+30*ms, elapsed+100*ms
			if tc.hard {
				tm.hardTime = elapsed
			}
			for _, due := range []bool{false, true} {
				tm.shouldStop = false
				want := (due && tc.wantLegacy) || (growthEnabled && tc.wantGrowth)
				if got := tm.checkSearchTime(3, tc.site, due); got != want {
					t.Fatalf("growth=%t due=%t: stop=%t, want %t", growthEnabled, due, got, want)
				}
			}
		})
	}

	t.Run("reused root clock", func(t *testing.T) {
		setSearchOptionForTest(t, &NodeCountOnce, 0)
		setSearchOptionForTest(t, &SearchV2, 0)
		now := time.Unix(1, 0)
		tm := newTimeManager(func() time.Time { return now })
		tm.SetTimeControl(SearchParams{WhiteTime: 10000, MovesToGo: 40}, true)
		tm.NewIteration()
		now = now.Add(20 * ms)
		tm.ReportCompletedIteration(false, true, 0.5)
		tm.NewIteration()
		now = now.Add(40 * ms)
		tm.ReportCompletedIteration(false, true, 0.5)

		// If the new root consumes the stale 20 ms and 40 ms samples,
		// the 80 ms growth forecast stops it before its first iteration.
		// The legacy 40 ms projection still fits.
		elapsed := now.Sub(tm.startTime)
		tm.softTime, tm.hardTime = elapsed+60*ms, elapsed+100*ms
		tm.checkCounter = 1023
		searcher, err := NewSearchEngineWithHash(1)
		if err != nil {
			t.Fatal(err)
		}
		info := searcher.SearchIterativeDeepeningWithCallback(controlTestPosition(t), 1, tm, nil)
		if info.Stopped || info.Depth != 1 || info.BestMove == EmptyMove {
			t.Fatalf("reused root stopped=%t depth=%d best move=%v", info.Stopped, info.Depth, info.BestMove)
		}
	})
}
