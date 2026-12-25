package engine

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestTimeManagementFinalMoveHardDeadline(t *testing.T) {
	for _, mode := range []int{0, 2} {
		for _, v2 := range []int{0, 1} {
			for _, once := range []int{0, 1} {
				t.Run(fmt.Sprintf("mode=%d/v2=%d/countOnce=%d", mode, v2, once), func(t *testing.T) {
					setTimeManagementOption(t, "TMMovesLeftMode", mode)
					setSearchOptionForTest(t, &SearchV2, v2)
					setSearchOptionForTest(t, &NodeCountOnce, once)
					pos, err := ParseFEN(strings.TrimPrefix(v2QuietMiddlegame, "position fen "))
					if err != nil {
						t.Fatal(err)
					}
					searcher, err := NewSearchEngineWithHash(1)
					if err != nil {
						t.Fatal(err)
					}
					if err := searcher.SelectHCEEvaluator(); err != nil {
						t.Fatal(err)
					}
					clock := &terminationObserverClock{now: time.Unix(123, 0)}
					tm := newTimeManager(clock.Now)
					if err := tm.SetMoveOverhead(0); err != nil {
						t.Fatal(err)
					}
					tm.SetTimeControl(SearchParams{WhiteTime: 8, MovesToGo: 1}, true)
					var observer searchTerminationObserver
					tm.setSearchTerminationObserver(&observer)
					nodes := 0
					searcher.worker.evaluator.nodeObserver = func() {
						nodes++
						if nodes == 2 {
							clock.Advance(tm.hardTime)
						}
					}
					result := searcher.SearchIterativeDeepeningWithCallback(pos, 1, tm, func(*SearchInfo) {
						t.Error("published depth 1 after its hard deadline")
					})
					if !result.Stopped || observer.IterationCount != 0 || observer.FirstReason != searchTerminationHardDeadline ||
						observer.FirstDepth != 1 || observer.FirstElapsed != tm.hardTime || nodes < 2 || nodes > 3 {
						t.Fatalf("stopped=%v, reason=%s, depth=%d, elapsed=%s, hard=%s, nodes=%d, completed=%d",
							result.Stopped, observer.FirstReason, observer.FirstDepth, observer.FirstElapsed, tm.hardTime, nodes, observer.IterationCount)
					}
				})
			}
		}
	}
}

func TestV2MultiPVDepthOneClock(t *testing.T) {
	setSearchOptionForTest(t, &NodeCountOnce, 0)
	pos, err := ParseFEN(strings.TrimPrefix(v2QuietMiddlegame, "position fen "))
	if err != nil {
		t.Fatal(err)
	}
	moves := GenerateLegalMoves(pos)
	start := time.Unix(123, 0)
	for _, tc := range []struct {
		name         string
		expireAtRead int
	}{
		{"before second pass", 2},
		{"during second pass", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			searcher, err := NewSearchEngineWithHash(1)
			if err != nil {
				t.Fatal(err)
			}
			reads := 0
			tm := newTimeManager(func() time.Time {
				reads++
				if reads >= tc.expireAtRead {
					return start.Add(time.Millisecond)
				}
				return start
			})
			if err := tm.SetMoveOverhead(0); err != nil {
				t.Fatal(err)
			}
			tm.SetTimeControlAt(SearchParams{WhiteTime: 2, BlackTime: 2}, true, start)
			// NewIteration reads first, supplemental admission second. Make the
			// first in-pass poll due so it observes a deadline that expires there.
			tm.checkCounter = 1023
			var observer searchTerminationObserver
			tm.setSearchTerminationObserver(&observer)
			updates := 0
			result := searcher.searchIterativeDeepeningPreparedWithRoot(pos, 1, tm, func(*SearchInfo) { updates++ }, nil, rootSearchOptions{multiPV: 64})
			if !result.Stopped || observer.FirstReason != searchTerminationHardDeadline || observer.FirstDepth != 1 {
				t.Fatalf("expected a hard deadline at depth 1, got stopped=%v, %s at depth %d", result.Stopped, observer.FirstReason, observer.FirstDepth)
			}
			if updates != 0 || len(result.rootLines) != 0 || result.Nodes == 0 || !slices.Contains(moves, result.BestMove) {
				t.Fatalf("expected a searched fallback and no partial depth, got %v, %d nodes, %d updates and %d lines",
					result.BestMove, result.Nodes, updates, len(result.rootLines))
			}
			if reads != tc.expireAtRead {
				t.Fatalf("read clock %d times, expected %d", reads, tc.expireAtRead)
			}
		})
	}
}

const v2ForcedReplyFEN = "7k/8/8/8/8/6r1/5n2/7K w - - 10 1"

func TestV2ClockedForcedReplyCap(t *testing.T) {
	setSearchOptionForTest(t, &SearchV2, 1)
	for _, tc := range []struct {
		name, fen, move string
		wantDepth       int
	}{
		{"Restricted", strings.TrimPrefix(v2QuietMiddlegame, "position fen "), "a2a3", 6},
		{"Forced", v2ForcedReplyFEN, "", 4},
		{"ForcedRestricted", v2ForcedReplyFEN, "h1h2", 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pos, err := ParseFEN(tc.fen)
			if err != nil {
				t.Fatal(err)
			}
			legal := GenerateLegalMoves(pos)
			if (tc.name == "Restricted" && len(legal) <= 1) || (tc.name != "Restricted" && len(legal) != 1) {
				t.Fatalf("unexpected legal move count: %d", len(legal))
			}
			wantMove := legal[0]
			root := rootSearchOptions{}
			if tc.move != "" {
				wantMove, err = ParseUCIMove(pos, tc.move)
				if err != nil {
					t.Fatal(err)
				}
				root.moves = []Move{wantMove}
			}

			searcher, err := NewSearchEngineWithHash(1)
			if err != nil {
				t.Fatal(err)
			}
			if err := searcher.SelectHCEEvaluator(); err != nil {
				t.Fatal(err)
			}
			tm := newTimeManager(func() time.Time { return time.Unix(123, 0) })
			tm.SetTimeControl(SearchParams{WhiteTime: 60000, BlackTime: 60000}, true)
			depth := 0
			result := searcher.searchIterativeDeepeningPreparedWithRoot(pos, 6, tm, func(info *SearchInfo) {
				depth = info.Depth
			}, nil, root)
			t.Logf("completed depth=%d bestmove=%s", depth, result.BestMove.ToString())
			if depth != tc.wantDepth || result.BestMove != wantMove {
				t.Fatalf("depth=%d bestmove=%v, want depth=%d bestmove=%v", depth, result.BestMove, tc.wantDepth, wantMove)
			}
		})
	}
}
