package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/ehrlich-b/ngn/internal/uci"
)

func sampleClockGame(epoch time.Time) (gameOutcome, runConfig) {
	game := gameOutcome{pairID: 1, game: spec{newIsWhite: false}, clock: []uci.MoveClock{
		{Ply: 7, White: true, GoCommand: "go wtime 60000 btime 60000 winc 600 binc 600",
			GoAt: epoch.Add(time.Second), BestMoveAt: epoch.Add(1042*time.Millisecond + 250*time.Microsecond),
			InfoTimeMS: 40, ChargedMS: 42, BankAfterChargeMS: 59958},
	}}
	return game, runConfig{clockGamePrefix: "RodentV1.2/024", newPath: "/bin/ngn", basePath: "/bin/rodent"}
}

func TestClockSidecar(t *testing.T) {
	pgn := filepath.Join(t.TempDir(), "games.pgn")
	log, err := openClockLog(pgn)
	if err != nil {
		t.Fatal(err)
	}
	epoch := time.Now()
	game, cfg := sampleClockGame(epoch)
	game.clock = append(game.clock, uci.MoveClock{
		Ply: 8, GoCommand: "go wtime 60558 btime 60000 winc 600 binc 600",
		GoAt: epoch.Add(2 * time.Second), BestMoveAt: epoch.Add(2060 * time.Millisecond),
		InfoTimeMS: -1, ChargedMS: 60, BankAfterChargeMS: 59940,
	})
	if err := log.writeGame(epoch, game, cfg); err != nil {
		t.Fatal(err)
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(filepath.Join(filepath.Dir(pgn), "games.clock.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	var first, second clockRecord
	if err := decoder.Decode(&first); err != nil {
		t.Fatal(err)
	}
	if err := decoder.Decode(&second); err != nil {
		t.Fatal(err)
	}
	if err := decoder.Decode(new(clockRecord)); err != io.EOF {
		t.Fatalf("extra JSONL rows: %v", err)
	}
	if first.GameID != "RodentV1.2/024/2.2" || first.Ply != 7 || first.Side != "white" ||
		first.Engine != "rodent" || first.GoCommand != game.clock[0].GoCommand ||
		first.GoNS != 1e9 || first.BestMoveNS != 1042250000 ||
		first.InfoTimeMS == nil || *first.InfoTimeMS != 40 ||
		first.RunnerLatencyMS == nil || *first.RunnerLatencyMS != 2.25 ||
		first.ChargedMS != 42 || first.BankAfterChargeMS != 59958 || first.TimeForfeit {
		t.Fatalf("first record: %+v", first)
	}
	if second.GameID != first.GameID || second.Ply != 8 || second.Side != "black" ||
		second.Engine != "ngn" || second.InfoTimeMS != nil || second.RunnerLatencyMS != nil {
		t.Fatalf("second record: %+v", second)
	}
}

func BenchmarkClockWrite(b *testing.B) {
	pgn := filepath.Join(b.TempDir(), "games.pgn")
	log, err := openClockLog(pgn)
	if err != nil {
		b.Fatal(err)
	}
	defer log.Close()
	epoch := time.Now()
	game, cfg := sampleClockGame(epoch)
	durations := make([]time.Duration, b.N)
	for i := range durations {
		start := time.Now()
		if err := log.writeGame(epoch, game, cfg); err != nil {
			b.Fatal(err)
		}
		durations[i] = time.Since(start)
	}
	b.StopTimer()
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	b.ReportMetric(float64(durations[len(durations)-1-len(durations)/200].Nanoseconds()), "write-p99.5-ns")
}
