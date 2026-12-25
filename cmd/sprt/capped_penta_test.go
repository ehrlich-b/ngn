package main

import (
	"flag"
	"math"
	"strings"
	"testing"

	"github.com/ehrlich-b/ngn/internal/uci"
)

func TestCappedPentaPreset(t *testing.T) {
	for _, args := range [][]string{nil, {"-elo0=0", "-alpha=.05", "-maxgames=2000"}, {"-maxgames=2002"}} {
		flags := flag.NewFlagSet("sprt", flag.ContinueOnError)
		elo0 := flags.Float64("elo0", -3, "")
		elo1 := flags.Float64("elo1", 3, "")
		alpha := flags.Float64("alpha", .05, "")
		beta := flags.Float64("beta", .05, "")
		minGames := flags.Int("mingames", 200, "")
		maxGames := flags.Int("maxgames", 20000, "")
		if err := flags.Parse(args); err != nil {
			t.Fatal(err)
		}
		err := configureCappedPenta(flags)
		if len(args) == 1 {
			if err == nil {
				t.Fatal("accepted a conflicting cap")
			}
			continue
		}
		if err != nil || *elo0 != 0 || *elo1 != 10 || *alpha != .05 || *beta != .05 || *minGames != 400 || *maxGames != 2000 {
			t.Fatalf("wrong preset: Elo [%v,%v], alpha=%v beta=%v games [%v,%v], err=%v",
				*elo0, *elo1, *alpha, *beta, *minGames, *maxGames, err)
		}
	}
}

func TestCappedPentaSynthetic(t *testing.T) {
	bound := math.Log(19)
	cfg := runConfig{cappedPenta: true, elo0: 0, elo1: 10, lower: -bound, upper: bound, minGames: 400, maxGames: 2000}
	for _, tc := range []struct {
		name   string
		first  uci.Outcome
		second uci.Outcome
		bin    int
		want   string
	}{
		{"all draws", uci.Draw, uci.Draw, 2, "H0 ACCEPTED"},
		{"zero variance with decisive games", uci.Win, uci.Loss, 2, "H0 ACCEPTED"},
		{"one-sided wins", uci.Win, uci.Win, 4, "H1 ACCEPTED"},
		{"one-sided losses", uci.Loss, uci.Loss, 0, "H0 ACCEPTED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			penta := pairScores{pending: make(map[int]float64)}
			for id := 0; id < 200; id++ {
				if penta.add(id, tc.first) || !penta.add(id, tc.second) {
					t.Fatalf("pair %d completed at the wrong game", id)
				}
			}
			if penta.bins[tc.bin] != 200 {
				t.Fatalf("wrong bins: %v", penta.bins)
			}
			llr, pairs, _, _, _ := pentaStats(penta.bins, cfg.elo0, cfg.elo1)
			if math.IsNaN(llr) || math.IsInf(llr, 0) {
				t.Fatalf("nonfinite pLLR: %g", llr)
			}
			if verdict := cfg.stopVerdict(400, 199, true, llr); verdict != "" {
				t.Fatalf("stopped on fewer than 400 paired games: %s", verdict)
			}
			if verdict := cfg.stopVerdict(400, pairs, true, llr); !strings.HasPrefix(verdict, tc.want) {
				t.Fatalf("400 games at pLLR %g: got %q, want %q", llr, verdict, tc.want)
			}
			t.Logf("%d complete pairs, pLLR %+.3f, %s", pairs, llr, tc.want)
		})
	}
}

func TestCappedPentaBoundaryAndCap(t *testing.T) {
	bound := math.Log(19)
	cfg := runConfig{cappedPenta: true, lower: -bound, upper: bound, minGames: 400, maxGames: 2000}
	legacy := cfg
	legacy.cappedPenta = false
	for _, tc := range []struct {
		name      string
		games     int
		pairs     int
		completed bool
		llr       float64
		want      string
	}{
		{"incomplete pair", 401, 200, false, bound, ""},
		{"upper equality", 401, 200, true, bound, "H1 ACCEPTED"},
		{"lower equality", 401, 200, true, -bound, "H0 ACCEPTED"},
		{"inside upper bound", 400, 200, true, math.Nextafter(bound, 0), ""},
		{"inside lower bound", 400, 200, true, math.Nextafter(-bound, 0), ""},
		{"cap at lower bound", 2000, 1000, true, -bound, "INCONCLUSIVE (reached the game cap)"},
		{"cap at upper bound", 2000, 1000, true, bound, "INCONCLUSIVE (reached the game cap)"},
		{"cap inside bounds", 2000, 1000, true, 0, "INCONCLUSIVE (reached the game cap)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := cfg.stopVerdict(tc.games, tc.pairs, tc.completed, tc.llr)
			if (tc.want == "" && got != "") || !strings.HasPrefix(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
	if got := legacy.stopVerdict(400, 199, false, bound); !strings.HasPrefix(got, "H1 ACCEPTED") {
		t.Fatalf("legacy raw-game minimum changed: %s", got)
	}
	if got := legacy.stopVerdict(2000, 1000, true, -bound); !strings.HasPrefix(got, "H0 ACCEPTED") {
		t.Fatalf("legacy boundary check at the cap changed: %s", got)
	}
}

func TestCappedPentaDrainKeepsDecision(t *testing.T) {
	cfg := runConfig{cappedPenta: true, elo1: 10, minGames: 2, maxGames: 6, lower: -.0005, upper: .0005}
	specs := []spec{
		{pairID: 0, newIsWhite: true}, {pairID: 0},
		{pairID: 1, newIsWhite: true}, {pairID: 1},
		{pairID: 2, newIsWhite: true}, {pairID: 2},
	}
	jobs := make(chan [2]spec)
	results := make(chan gameOutcome)
	admitted := make(chan [2]int, 3)
	var attempts []string
	go func() {
		defer close(results)
		defer close(admitted)
		first, second := <-jobs, <-jobs
		admitted <- [2]int{first[0].pairID, first[1].pairID}
		admitted <- [2]int{second[0].pairID, second[1].pairID}
		send := func(game spec, outcome uci.Outcome) {
			results <- gameOutcome{pairID: game.pairID, res: uci.GameResult{Res: outcome}}
		}
		send(first[0], uci.Win)
		playCappedPair(second, func(game spec) string {
			attempts = append(attempts, (gameOutcome{pairID: game.pairID, game: game}).round())
			if len(attempts) == 1 {
				send(game, uci.Loss)
				send(first[1], uci.Win)
				for pair := range jobs {
					admitted <- [2]int{pair[0].pairID, pair[1].pairID}
				}
				return ""
			}
			if len(attempts) == 2 {
				return watchdogVoid
			}
			send(game, uci.Loss)
			return ""
		}, results, false)
	}()

	penta := pairScores{pending: make(map[int]float64)}
	var decision sprtDecision
	var games int
	collectPairedResults(specs, jobs, results, func(outcome gameOutcome) bool {
		if outcome.failure != "" {
			t.Errorf("unexpected failure draining round %s: %s", outcome.round(), outcome.failure)
			return true
		}
		games++
		completed := penta.add(outcome.pairID, outcome.res.Res)
		llr, pairs, _, _, _ := pentaStats(penta.bins, cfg.elo0, cfg.elo1)
		return decision.observe(cfg, games, pairs, completed, llr)
	})

	var seen [][2]int
	for pair := range admitted {
		seen = append(seen, pair)
	}
	if len(seen) != 2 || seen[0] != [2]int{0, 0} || seen[1] != [2]int{1, 1} {
		t.Fatalf("wrong admitted pairs: %v", seen)
	}
	if got := strings.Join(attempts, ", "); got != "2.1, 2.2, 2.2" {
		t.Fatalf("wrong drain attempts: %s", got)
	}
	finalLLR, finalPairs, _, _, _ := pentaStats(penta.bins, cfg.elo0, cfg.elo1)
	if games != 4 || finalPairs != 2 || finalLLR > cfg.lower {
		t.Fatalf("drain did not move pLLR past the opposite bound: %d games, %d pairs, %g", games, finalPairs, finalLLR)
	}
	if decision.games != 3 || decision.pairs != 1 || decision.llr < cfg.upper || !strings.HasPrefix(decision.verdict, "H1 ACCEPTED") {
		t.Fatalf("decision snapshot was lost or changed: %+v", decision)
	}
	t.Logf("decision pLLR %+.6f over %d complete pair, retried round 2.2 and drained %d game and %d pair, final pLLR %+.6f",
		decision.llr, decision.pairs, games-decision.games, finalPairs-decision.pairs, finalLLR)
}

func TestCappedPentaWatchdogReportsMissingRounds(t *testing.T) {
	pair := [2]spec{{pairID: 4, newIsWhite: true}, {pairID: 4}}
	for _, tc := range []struct {
		name       string
		noRetries  bool
		lastReason string
		attempts   int
	}{
		{"persistent timeout", false, watchdogVoid, 2},
		{"restart failure", false, "engine restart failed", 2},
		{"strict timeout", true, watchdogVoid, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			results := make(chan gameOutcome, len(pair))
			attempts := 0
			completed := playCappedPair(pair, func(game spec) string {
				if game.pairID != 4 || !game.newIsWhite {
					t.Fatal("attempted the skipped partner")
				}
				attempts++
				if attempts == 1 {
					return watchdogVoid
				}
				return tc.lastReason
			}, results, tc.noRetries)
			if completed || attempts != tc.attempts || len(results) != 2 {
				t.Fatalf("completed=%t attempts=%d missing rounds=%d", completed, attempts, len(results))
			}
			failed, skipped := <-results, <-results
			if failed.round() != "5.1" || failed.failure != tc.lastReason || skipped.round() != "5.2" || skipped.failure != "partner failed" {
				t.Fatalf("wrong failure reports: %s (%s), %s (%s)", failed.round(), failed.failure, skipped.round(), skipped.failure)
			}
			t.Logf("missing rounds %s (%s), %s (%s) after %d attempts", failed.round(), failed.failure, skipped.round(), skipped.failure, attempts)
		})
	}
}
