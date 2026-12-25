package engine

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func setTimeManagementOption(t *testing.T, name string, value int) {
	t.Helper()
	for _, param := range TunableSearchParams {
		if param.Name == name {
			old := *param.Ptr
			t.Cleanup(func() { *param.Ptr = old })
			if !setTunableParam(name, strconv.Itoa(value)) || *param.Ptr != value {
				t.Fatalf("%s did not accept %d", name, value)
			}
			return
		}
	}
	t.Fatalf("missing UCI spin %s", name)
}

func TestTimeManagementDefault(t *testing.T) {
	if tmCumulativeNodes != 1 || !timeManagementOptionsEnabled() {
		t.Fatalf("defaults: TMCumulativeNodes=%d, time management options enabled=%t; want 1 and true",
			tmCumulativeNodes, timeManagementOptionsEnabled())
	}
}

func TestTimeManagementMovesLeftMode(t *testing.T) {
	setTimeManagementOption(t, "TMMovesLeft", 0)
	tm := NewTimeManager()
	tm.movesPlayed, tm.gamePhase = 20, Middlegame
	params := SearchParams{WhiteTime: 10000}
	tm.SetTimeControl(params, true)
	if want := 985 * time.Millisecond; tm.softTime != want {
		t.Fatalf("legacy soft limit = %s, want %s", tm.softTime, want)
	}

	setTimeManagementOption(t, "TMMovesLeftMode", 2)
	for _, tc := range []struct {
		name string
		inc  int
		mtg  int
		want float64
	}{
		{"sudden death", 0, 0, 30},
		{"halfway to knee", 50, 0, 20},
		{"fractional horizon", 33, 0, 23.4},
		{"at knee", 100, 0, 10},
		{"above knee", 200, 0, 10},
		{"explicit moves", 0, 40, 40},
		{"explicit final move", 100, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params.WhiteInc, params.MovesToGo = tc.inc, tc.mtg
			tm.SetTimeControl(params, true)
			if got := tm.tournamentMovesRemaining(); got < tc.want-1e-9 || got > tc.want+1e-9 {
				t.Fatalf("horizon = %g, want %g", got, tc.want)
			}
			want := time.Duration(float64(9850*time.Millisecond)/tc.want + float64(time.Duration(tc.inc)*time.Millisecond)*0.8)
			if delta := tm.softTime - want; delta < -1 || delta > 1 {
				t.Fatalf("soft limit = %s, want %s", tm.softTime, want)
			}
		})
	}

	setTimeManagementOption(t, "TMIncKneePct", 2)
	params.WhiteInc, params.MovesToGo = 100, 0
	tm.SetTimeControl(params, true)
	if got := tm.tournamentMovesRemaining(); got != 20 {
		t.Fatalf("horizon with 2%% knee = %g, want 20", got)
	}
	setTimeManagementOption(t, "TMMovesLeft", 1)
	tm.SetTimeControl(params, true)
	if got := tm.tournamentMovesRemaining(); got != 30 {
		t.Fatalf("horizon with legacy TMMovesLeft=1 = %g, want 30", got)
	}
}

func TestTimeManagementCumulativeNodes(t *testing.T) {
	for _, tc := range []struct {
		name string
		v2   int
		once int
	}{{"v1", 0, 0}, {"v2", 1, 0}, {"v2 count once", 1, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			setSearchOptionForTest(t, &SearchV2, tc.v2)
			setSearchOptionForTest(t, &NodeCountOnce, tc.once)
			setSearchOptionForTest(t, &ASP_INIT, 1)
			setSearchOptionForTest(t, &v2AspBase, 4)
			type iteration struct {
				nodes uint64
				share float64
				move  Move
			}
			run := func(enabled int) []iteration {
				setTimeManagementOption(t, "TMCumulativeNodes", enabled)
				tm := newTimeManager(func() time.Time { return time.Unix(123, 0) })
				tm.SetTimeControl(SearchParams{WhiteTime: 60000}, true)
				var observer searchTerminationObserver
				tm.setSearchTerminationObserver(&observer)
				var observations []iteration
				runTimeManagementTestSearch(t, tm, func(info *SearchInfo) {
					if enabled == 1 {
						var total uint64
						for _, nodes := range info.rootMoveNodes {
							total += nodes
						}
						if total == 0 || total != info.Nodes {
							t.Fatalf("depth %d: root moves account for %d of %d nodes", info.Depth, total, info.Nodes)
						}
						want := float64(info.rootMoveNodes[info.BestMove]) / float64(total)
						if tm.bestMoveNodeFraction != want {
							t.Fatalf("depth %d: cumulative share %g, want %g", info.Depth, tm.bestMoveNodeFraction, want)
						}
					}
					observations = append(observations, iteration{info.Nodes, tm.bestMoveNodeFraction, info.BestMove})
				})
				for _, iteration := range observer.Iterations[:observer.IterationCount] {
					if iteration.AspirationAttempts > 1 {
						return observations
					}
				}
				t.Fatal("fixture did not complete an aspiration re-search")
				return nil
			}

			legacy, cumulative := run(0), run(1)
			if len(legacy) != 6 || len(cumulative) != len(legacy) {
				t.Fatalf("completed depths: legacy=%d, cumulative=%d", len(legacy), len(cumulative))
			}
			changed := false
			for i, old := range legacy {
				current := cumulative[i]
				if current.nodes != old.nodes || current.move != old.move {
					t.Fatalf("depth %d: fixed-clock searches visited different trees", i+1)
				}
				changed = changed || current.share != old.share
			}
			if !changed {
				t.Fatal("cumulative accounting never changed the best-move node share")
			}
		})
	}
}

func runTimeManagementTestSearch(t *testing.T, tm *TimeManager, callback DepthCallback) {
	t.Helper()
	const fen = "r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1"
	pos, err := ParseFEN(fen)
	if err != nil {
		t.Fatal(err)
	}
	searcher, err := NewSearchEngineWithHash(1)
	if err != nil {
		t.Fatal(err)
	}
	searcher.SearchIterativeDeepeningWithCallback(pos, 6, tm, callback)
}

func TestTimeManagementSoftBounds(t *testing.T) {
	tm := NewTimeManager()
	tm.SetTimeControl(SearchParams{WhiteTime: 40000, MovesToGo: 40}, true)
	tm.softTime = time.Second

	t.Run("adjust minimum", func(t *testing.T) {
		tm.stableIters, tm.bestMoveNodeFraction = 10, 1
		legacy := tm.tournamentSoftTime()
		setTimeManagementOption(t, "TMSoftMinPct", 50)
		if got := tm.tournamentSoftTime(); got != 500*time.Millisecond || got >= legacy {
			t.Fatalf("50%% lower bound: got %s, default was %s", got, legacy)
		}
		setTimeManagementOption(t, "TMSoftMinPct", 90)
		if got := tm.tournamentSoftTime(); got != 900*time.Millisecond || got <= legacy {
			t.Fatalf("90%% lower bound: got %s, default was %s", got, legacy)
		}
	})

	t.Run("raise maximum", func(t *testing.T) {
		tm.stableIters, tm.bestMoveNodeFraction = 0, 0.125
		if got := tm.tournamentSoftTime(); got != 1400*time.Millisecond {
			t.Fatalf("default upper bound: got %s", got)
		}
		setTimeManagementOption(t, "TMSoftMaxPct", 185)
		if got := tm.tournamentSoftTime(); got != 1560*time.Millisecond {
			t.Fatalf("185%% upper bound: got %s, want unbounded 1560ms", got)
		}
		tm.scoreTime.enabled = true
		tm.scoreTime.loss = 100
		if got := tm.tournamentSoftTime(); got != 1850*time.Millisecond {
			t.Fatalf("score-extended soft target = %s, want 1850ms", got)
		}
	})

	t.Run("last move respects hard", func(t *testing.T) {
		setTimeManagementOption(t, "TMSoftMaxPct", 185)
		tm.SetTimeControl(SearchParams{WhiteTime: 10000, WhiteInc: 500, MovesToGo: 1}, true)
		if got := tm.tournamentSoftTime(); got != tm.hardTime || got > 9950*time.Millisecond {
			t.Fatalf("last-move soft limit = %s, hard limit = %s", got, tm.hardTime)
		}
		if got := tm.tournamentStopReason(4, tm.hardTime); got != searchTerminationHardDeadline {
			t.Fatalf("last-move deadline gave %s", got)
		}
	})
}

func TestTimeManagementSoftProjection(t *testing.T) {
	tm := NewTimeManager()
	tm.SetTimeControl(SearchParams{WhiteTime: 40150, MovesToGo: 40}, true)
	tm.stableIters = 3
	tm.lastIterationTime = 200*time.Millisecond + 9
	if !tm.shouldStopTournamentSearch(4, 850*time.Millisecond) {
		t.Fatal("100% projection should stop at 850ms")
	}
	setTimeManagementOption(t, "TMSoftProjPct", 70)
	boundary := 860*time.Millisecond - 6
	if tm.shouldStopTournamentSearch(4, boundary) || !tm.shouldStopTournamentSearch(4, boundary+1) {
		t.Fatal("70% projection should stop on the first nanosecond past the soft target")
	}
	setTimeManagementOption(t, "TMSoftProjPct", 0)
	if tm.shouldStopTournamentSearch(4, time.Second) || !tm.shouldStopTournamentSearch(4, time.Second+1) {
		t.Fatal("0% projection should charge only elapsed time")
	}
	tm.lastIterationTime = 0
	if !tm.shouldStopTournamentSearch(4, time.Second) {
		t.Fatal("with no completed iteration, reaching the soft target should stop")
	}
	if got := tm.tournamentStopReason(0, tm.hardTime); got != searchTerminationHardDeadline {
		t.Fatalf("hard ceiling gave %s", got)
	}
}

func TestTimeManagementOptionIsolation(t *testing.T) {
	for _, opt := range []struct {
		name  string
		value int
		def   int
	}{{"TMMovesLeftMode", 2, 0}, {"TMCumulativeNodes", 0, 1}, {"TMSoftMinPct", 50, 72},
		{"TMSoftMaxPct", 185, 140}, {"TMSoftProjPct", 70, 100}} {
		t.Run(opt.name, func(t *testing.T) {
			cumulative := opt.name == "TMCumulativeNodes"
			if cumulative {
				setSearchOptionForTest(t, &SearchV2, 1)
				setSearchOptionForTest(t, &v2AspBase, 4)
			}
			changed := false
			for _, tc := range []struct {
				bank, inc, mtg, overhead, stability int
				last                                time.Duration
			}{
				{60000, 0, 0, 100, 10, 90 * time.Millisecond},
				{10000, 100, 0, 100, 0, 90 * time.Millisecond},
				{10000, 100, 40, 100, 0, 90 * time.Millisecond},
				{10000, 500, 1, 100, 0, 90 * time.Millisecond},
				{101, 100, 1, 100, 0, time.Millisecond},
				{30, 200, 2, 100, 10, time.Millisecond},
				{0, 0, 1, 100, 0, 0},
			} {
				bank := time.Duration(max(0, tc.bank-tc.overhead)) * time.Millisecond
				run := func(value int) (*TimeManager, []time.Duration) {
					setTimeManagementOption(t, opt.name, value)
					tm := newTimeManager(func() time.Time { return time.Unix(123, 0) })
					if err := tm.SetMoveOverhead(tc.overhead); err != nil {
						t.Fatal(err)
					}
					tm.SetTimeControl(SearchParams{WhiteTime: tc.bank, WhiteInc: tc.inc, MovesToGo: tc.mtg}, true)
					if cumulative {
						var limits []time.Duration
						runTimeManagementTestSearch(t, tm, func(info *SearchInfo) {
							limit := tm.tournamentSoftTime()
							if value == 1 && (limit > tm.hardTime || limit > bank) {
								t.Fatalf("clock %+v, depth %d: scaled=%s hard=%s bank=%s", tc, info.Depth, limit, tm.hardTime, bank)
							}
							limits = append(limits, limit)
						})
						return tm, limits
					}
					tm.bestMoveNodeFraction = 0.01
					if tc.stability == 10 {
						tm.bestMoveNodeFraction = 1
					}
					tm.stableIters, tm.lastIterationTime = tc.stability, tc.last
					return tm, nil
				}
				baselineValue, checkedValue := opt.def, opt.value
				if cumulative {
					// Check the bank safeguard with cumulative counting enabled.
					baselineValue, checkedValue = opt.value, opt.def
				}
				baseline, legacyLimits := run(baselineValue)
				old, _ := firstTournamentStop(baseline, 4)
				enabled, limits := run(checkedValue)

				at, reason := firstTournamentStop(enabled, 4)
				if scaled := enabled.tournamentSoftTime(); scaled > enabled.hardTime ||
					enabled.softTime > enabled.hardTime || enabled.hardTime > bank || at > enabled.hardTime ||
					enabled.tournamentStopReason(4, enabled.hardTime) != searchTerminationHardDeadline {
					t.Fatalf("clock %+v: scaled=%s soft=%s hard=%s bank=%s stop=%s (%s)",
						tc, scaled, enabled.softTime, enabled.hardTime, bank, at, reason)
				}
				// Only count a change on clocks with room to think. The bank safeguard
				// alone would change limits on the tiny-bank cases.
				if tc.mtg != 1 && tc.bank >= 10000 {
					changed = changed || at != old || enabled.softTime != baseline.softTime ||
						enabled.hardTime != baseline.hardTime || !slices.Equal(limits, legacyLimits)
				}
			}
			if !changed {
				t.Fatalf("%s never changed a budget or stop boundary on a playable clock", opt.name)
			}
		})
	}
}

func TestTimeManagementUCIOptions(t *testing.T) {
	clock := &uciFakeClock{now: time.Unix(123, 0)}
	uci := newLifecycleTestUCI(t, clock)
	uci.advertiseTunables = true
	var output bytes.Buffer
	uci.handleUCI(&output)
	for _, opt := range []struct {
		name          string
		def, min, max int
		probe         int
	}{
		{"TMMovesLeftMode", 0, 0, 2, 2},
		{"TMIncKneePct", 1, 1, 100, 2},
		{"TMCumulativeNodes", 1, 0, 1, 0},
		{"TMSoftMinPct", 72, 0, 100, 50},
		{"TMSoftMaxPct", 140, 100, 300, 185},
		{"TMSoftProjPct", 100, 0, 100, 70},
	} {
		want := fmt.Sprintf("option name %s type spin default %d min %d max %d\n", opt.name, opt.def, opt.min, opt.max)
		if !strings.Contains(output.String(), want) {
			t.Errorf("missing UCI declaration %q", want)
		}
		setTimeManagementOption(t, opt.name, opt.def)
		uci.handleSetOption([]string{"name", opt.name, "value", strconv.Itoa(opt.probe)}, io.Discard)
		for _, param := range TunableSearchParams {
			if param.Name == opt.name && *param.Ptr != opt.probe {
				t.Errorf("UCI setoption left %s at %d, want %d", opt.name, *param.Ptr, opt.probe)
			}
		}
	}

	// The new mode uses the current position and ply, even on a fresh manager.
	uci.movesPlayed = 40
	session, ok := uci.beginSearchSession(clock.Now(), SearchParams{WhiteTime: 10000}, false)
	if !ok {
		t.Fatal("failed to start UCI session")
	}
	defer uci.finishSearchSession(session)
	if !uci.prepareSearchSession(session, io.Discard) {
		t.Fatal("failed to prepare UCI session")
	}
	tm := session.timeManager
	if want := time.Duration(float64(tm.baseTime-tm.emergencyTime-tm.moveOverhead) / 30); tm.softTime != want {
		t.Fatalf("UCI soft target = %s, want %s for a 30-move horizon", tm.softTime, want)
	}
}
