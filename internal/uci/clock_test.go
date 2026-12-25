package uci

import (
	"bufio"
	"fmt"
	"io"
	"sort"
	"strings"
	"testing"
	"time"
)

func clockTranscript(lines io.Reader) *Engine {
	return &Engine{stdin: bufio.NewWriter(io.Discard), stdout: bufio.NewScanner(lines)}
}

func TestMoveClockTranscript(t *testing.T) {
	var samples []MoveClock
	white := clockTranscript(strings.NewReader("readyok\n" +
		"info depth 2 time 13 score cp 42\ninfo depth 3 time 17 pv e2e4\n" +
		"info depth 3 currmove e2e4\ninfo string fake time 999\n" +
		"info depth 4 time invalid\nbestmove e2e4\n" +
		"info depth 3 score cp 42 pv g1f3\nbestmove g1f3\n"))
	black := scriptedEngine("e7e5")
	got := PlayGame(white, black, nil, true,
		GameConfig{TCTimeMs: 60000, TCIncMs: 600, MaxMoves: 3, ClockOut: &samples})
	if got != (GameResult{Draw, "max-moves"}) || len(samples) != 3 {
		t.Fatalf("result=%+v samples=%+v", got, samples)
	}
	wantTimes := []int64{17, -1, -1}
	whiteBank, blackBank := 60000, 60000
	for i, sample := range samples {
		if sample.Ply != i+1 || sample.White != (i%2 == 0) || sample.InfoTimeMS != wantTimes[i] ||
			sample.BestMoveAt.Before(sample.GoAt) || sample.TimeForfeit {
			t.Fatalf("unexpected sample: %+v", sample)
		}
		bank := &whiteBank
		if !sample.White {
			bank = &blackBank
		}
		if *bank-sample.ChargedMS != sample.BankAfterChargeMS {
			t.Fatalf("bank=%d sample=%+v", *bank, sample)
		}
		assertClockCommand(t, sample.GoCommand, whiteBank, blackBank, 600)
		*bank = sample.BankAfterChargeMS + 600
	}
}

func assertClockCommand(t *testing.T, command string, white, black, increment int) {
	t.Helper()
	want := fmt.Sprintf("go wtime %d btime %d winc %d binc %d", white, black, increment, increment)
	if command != want {
		t.Fatalf("go=%q want %q", command, want)
	}
}

type delayedClockReply struct {
	transcript *strings.Reader
	ready      bool
}

func (reply *delayedClockReply) Read(buf []byte) (int, error) {
	if !reply.ready {
		reply.ready = true
		return copy(buf, "readyok\n"), nil
	}
	if reply.transcript.Len() > 0 {
		time.Sleep(350 * time.Millisecond)
	}
	return reply.transcript.Read(buf)
}

func TestMoveClockForfeitTranscript(t *testing.T) {
	for _, tt := range []struct {
		name string
		info int64
	}{
		{"engine exceeded bank", 330},
		{"reported time within bank", 8},
	} {
		t.Run(tt.name, func(t *testing.T) {
			newEng := clockTranscript(&delayedClockReply{transcript: strings.NewReader(
				fmt.Sprintf("info depth 3 time %d\nbestmove e2e4\n", tt.info))})
			var played []string
			var samples []MoveClock
			got := PlayGame(newEng, scriptedEngine(), nil, true, GameConfig{
				TCTimeMs: 10, TCIncMs: 600, MaxMoves: 1, ClockOut: &samples, MovesOut: &played,
			})
			if got != (GameResult{Loss, "time-forfeit"}) || len(played) != 0 || len(samples) != 1 {
				t.Fatalf("result=%+v played=%v samples=%+v", got, played, samples)
			}
			sample := samples[0]
			if !sample.TimeForfeit || sample.InfoTimeMS != tt.info || sample.ChargedMS < 311 ||
				sample.BankAfterChargeMS != 10-sample.ChargedMS {
				t.Fatalf("unexpected forfeit sample: %+v", sample)
			}
		})
	}
}

func BenchmarkClockCapture(b *testing.B) {
	const tape = "readyok\ninfo depth 3 score cp 42 nodes 100 time 0 pv e2e4\n" +
		"info depth 4 score cp 37 nodes 200 time 0 pv e2e4 e7e5\nbestmove e2e4\n"
	samples := make([]MoveClock, 0, 1)
	durations := make([]time.Duration, b.N)
	cfg := GameConfig{TCTimeMs: 60000, TCIncMs: 600, MaxMoves: 1, ClockOut: &samples}
	for i := range durations {
		samples = samples[:0]
		white, black := clockTranscript(strings.NewReader(tape)), scriptedEngine()
		start := time.Now()
		result := PlayGame(white, black, nil, true, cfg)
		durations[i] = time.Since(start)
		if len(samples) != 1 || result.Reason != "max-moves" {
			b.Fatalf("result=%+v samples=%d", result, len(samples))
		}
	}
	b.StopTimer()
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	b.ReportMetric(float64(durations[len(durations)-1-len(durations)/200].Nanoseconds()), "capture-p99.5-ns")
}
