package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/ehrlich-b/ngn/internal/uci"
)

func TestSavedMatchPentaReplay(t *testing.T) {
	data := os.Getenv("SPRT_REPLAY_DATA")
	if data == "" {
		t.Skip("set SPRT_REPLAY_DATA to the directory containing the saved match PGNs and logs")
	}
	for _, match := range []string{"b4-1122/w90-vs-v-100000", "b4-1122/n7-vs-g1-100000", "p5-a2v3-1120"} {
		t.Run(match, func(t *testing.T) {
			replaySavedMatch(t, filepath.Join(data, match))
		})
	}
}

func replaySavedMatch(t *testing.T, dir string) {
	t.Helper()
	hypotheses := regexp.MustCompile(`^H0: elo<=([-+.0-9]+)\s+H1: elo>=([-+.0-9]+)`)
	gameLine := regexp.MustCompile(`^G([0-9]+)\s+.*\bpLLR\s+([+-][0-9]+\.[0-9]{2})\b`)
	finalLine := regexp.MustCompile(`^Penta Elo: .*\bpLLR\s+([+-][0-9]+\.[0-9]{2})\b`)
	const binsFormat = "Pentanomial [LL %d LD %d {LW,DD} %d WD %d WW %d] over %d pairs"
	var elo0, elo1 float64
	var progress []string
	var final string
	var expectedBins [5]int
	var expectedPairs int
	scanReplayFile(t, filepath.Join(dir, "match.log"), func(line string) {
		switch {
		case strings.HasPrefix(line, "H0:"):
			match := hypotheses.FindStringSubmatch(line)
			if len(match) != 3 {
				t.Fatalf("cannot read hypotheses from %q", line)
			}
			for i, elo := range []*float64{&elo0, &elo1} {
				value, err := strconv.ParseFloat(match[i+1], 64)
				if err != nil {
					t.Fatalf("cannot read hypothesis from %q: %v", line, err)
				}
				*elo = value
			}
		case gameLine.MatchString(line):
			match := gameLine.FindStringSubmatch(line)
			if match[1] != strconv.Itoa(len(progress)+1) {
				t.Fatalf("unexpected runner game index %s", match[1])
			}
			progress = append(progress, match[2])
		case strings.HasPrefix(line, "Pentanomial ["):
			if _, err := fmt.Sscanf(line, binsFormat,
				&expectedBins[0], &expectedBins[1], &expectedBins[2], &expectedBins[3], &expectedBins[4], &expectedPairs); err != nil {
				t.Fatalf("cannot read printed pentanomial bins: %v", err)
			}
		case finalLine.MatchString(line):
			final = finalLine.FindStringSubmatch(line)[1]
		}
	})
	if elo0 >= elo1 || len(progress) == 0 || final == "" || expectedPairs == 0 {
		t.Fatal("match log lacks hypotheses, game pLLR lines or a final penta summary")
	}

	penta := pairScores{pending: make(map[int]float64)}
	rounds := make(map[string]bool)
	tags := make(map[string]string)
	scanReplayFile(t, filepath.Join(dir, "games.pgn"), func(line string) {
		tag, value, ok := strings.Cut(strings.TrimPrefix(line, "["), " \"")
		if !strings.HasPrefix(line, "[") || !ok || !strings.HasSuffix(value, "\"]") {
			return
		}
		tags[tag] = strings.TrimSuffix(value, "\"]")
		if tag != "Result" {
			return
		}
		round := tags["Round"]
		pair, color, ok := strings.Cut(round, ".")
		id, err := strconv.Atoi(pair)
		white, black := tags["White"], tags["Black"]
		if !ok || err != nil || id < 1 || rounds[round] ||
			!(color == "1" && white == "candidate" && black == "base" ||
				color == "2" && white == "base" && black == "candidate") {
			t.Fatalf("invalid or duplicate PGN game: %v", tags)
		}
		var outcome uci.Outcome
		switch tags["Result"] {
		case "1/2-1/2":
			outcome = uci.Draw
		case "1-0", "0-1":
			outcome = uci.Loss
			if (tags["Result"] == "1-0") == (white == "candidate") {
				outcome = uci.Win
			}
		default:
			t.Fatalf("invalid PGN result: %v", tags)
		}
		rounds[round] = true
		tags = make(map[string]string)
		penta.add(id, outcome)
		llr, _, _, _, _ := pentaStats(penta.bins, elo0, elo1)
		game := len(rounds)
		if game > len(progress) {
			t.Fatalf("PGN has more games than the match log: found game %d", game)
		}
		if got := fmt.Sprintf("%+.2f", llr); got != progress[game-1] {
			t.Fatalf("game %d (PGN round %s): pLLR %s, runner %s", game, round, got, progress[game-1])
		}
	})
	if len(rounds) != len(progress) {
		t.Fatalf("PGN has %d games, log has %d", len(rounds), len(progress))
	}
	llr, pairs, _, _, _ := pentaStats(penta.bins, elo0, elo1)
	if got := fmt.Sprintf("%+.2f", llr); got != final || penta.bins != expectedBins || pairs != expectedPairs || len(penta.pending) != 0 {
		t.Fatalf("replay pLLR %s, bins %v, pairs %d, incomplete %d; runner pLLR %s, bins %v, pairs %d",
			got, penta.bins, pairs, len(penta.pending), final, expectedBins, expectedPairs)
	}
	t.Logf("Elo [%g,%g], matched %d printed game pLLRs to 0.01, bins %v, %d pairs, final pLLR %+.2f",
		elo0, elo1, len(rounds), penta.bins, pairs, llr)
}

func scanReplayFile(t *testing.T, file string, visit func(string)) {
	t.Helper()
	stream, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	scan := bufio.NewScanner(stream)
	for scan.Scan() {
		visit(scan.Text())
	}
	if err := scan.Err(); err != nil {
		t.Fatal(err)
	}
}
