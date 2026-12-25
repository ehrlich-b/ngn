package main

import (
	"flag"
	"fmt"
)

const watchdogVoid = "watchdog-void"

func configureCappedPenta(flags *flag.FlagSet) error {
	explicit := make(map[string]bool)
	flags.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
	for _, setting := range []struct{ name, value string }{
		{"elo0", "0"}, {"elo1", "10"}, {"alpha", "0.05"}, {"beta", "0.05"},
		{"mingames", "400"}, {"maxgames", "2000"},
	} {
		if explicit[setting.name] && flags.Lookup(setting.name).Value.String() != setting.value {
			return fmt.Errorf("-capped-penta requires -%s=%s", setting.name, setting.value)
		}
		if err := flags.Set(setting.name, setting.value); err != nil {
			return err
		}
	}
	return nil
}

func (cfg runConfig) stopVerdict(games, pairs int, completedPair bool, pLLR float64) string {
	if cfg.cappedPenta {
		if !completedPair {
			return ""
		}
		games = 2 * pairs
		if games >= cfg.maxGames {
			return "INCONCLUSIVE (reached the game cap)"
		}
	}
	if games < cfg.minGames {
		return ""
	}
	if pLLR >= cfg.upper {
		return fmt.Sprintf("H1 ACCEPTED: new is stronger (>= %.0f ELO)", cfg.elo1)
	}
	if pLLR <= cfg.lower {
		return fmt.Sprintf("H0 ACCEPTED: new is NOT better (<= %.0f ELO)", cfg.elo0)
	}
	return ""
}

// A watchdog void is unscored. Retry the same round before advancing in the
// pair. Report every missing round when the worker cannot finish the pair.
func playCappedPair(pair [2]spec, play func(spec) string, results chan<- gameOutcome, noRetries bool) bool {
	for i, game := range pair {
		outcome := gameOutcome{pairID: game.pairID, game: game}
		failure := play(game)
		if failure == watchdogVoid && !noRetries {
			fmt.Printf("WATCHDOG: retrying round %s\n", outcome.round())
			failure = play(game)
		}
		if failure != "" {
			outcome.failure = failure
			results <- outcome
			for _, skipped := range pair[i+1:] {
				results <- gameOutcome{pairID: skipped.pairID, game: skipped, failure: "partner failed"}
			}
			return false
		}
	}
	return true
}

// Only the collector can admit a pair. A decision or a failed pair closes
// admission, and workers finish the pairs they have already received.
func collectPairedResults(specs []spec, jobs chan<- [2]spec, results <-chan gameOutcome, collect func(gameOutcome) bool) {
	for len(specs) >= 2 {
		select {
		case jobs <- [2]spec{specs[0], specs[1]}:
			specs = specs[2:]
		case outcome, ok := <-results:
			if !ok || collect(outcome) {
				specs = nil
			}
		}
	}
	close(jobs)
	for outcome := range results {
		collect(outcome)
	}
}

type sprtDecision struct {
	verdict      string
	games, pairs int
	llr          float64
}

func (d *sprtDecision) observe(cfg runConfig, games, pairs int, completedPair bool, pLLR float64) bool {
	if d.verdict != "" {
		return false
	}
	verdict := cfg.stopVerdict(games, pairs, completedPair, pLLR)
	if verdict == "" {
		return false
	}
	*d = sprtDecision{verdict, games, pairs, pLLR}
	return true
}
