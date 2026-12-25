package uci

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/ehrlich-b/ngn/engine"
)

func TestSavedMove80FlagReplay(t *testing.T) {
	raw, err := os.ReadFile("testdata/move-80-flag.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Moves   []string
		Clocks  []ClockTrace
		Options []string
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(fixture.Options, "Move Overhead=1000") {
		t.Fatal("missing recorded overhead")
	}
	pos, err := engine.ParseFEN(StartFEN)
	if err != nil {
		t.Fatal(err)
	}
	const bookPlies = 6
	if len(fixture.Moves) != 158 || len(fixture.Clocks) != 153 {
		t.Fatal("incomplete move-80 recording")
	}
	white, black := 30000, 30000
	for ply := 0; ply <= len(fixture.Moves); ply++ {
		if ply >= bookPlies {
			row := fixture.Clocks[ply-bookPlies]
			move, side := ply/2+1, "black"
			bank := &black
			if pos.Turn() == engine.White {
				side, bank = "white", &white
			}
			toGo := movesToGo(40, move-1)
			remaining, flagged := clockAfterCharge(*bank, row.ElapsedMs)
			renewal := 0
			if toGo == 1 && !flagged {
				renewal = 30000
			}
			if row.Side != side || row.Move != move || row.MovesToGo != toGo ||
				row.WhiteMs != white || row.BlackMs != black || row.AllottedMs != 30000 ||
				row.Flag != flagged || row.RemainingMs != remaining ||
				row.RenewalMs != renewal || row.AfterMs != remaining+renewal || row.Error != "" {
				t.Fatalf("ply %d: recorded %+v, replay bank %d/%d, movestogo %d, after %d, flag %v",
					ply+1, row, white, black, toGo, remaining+renewal, flagged)
			}
			if ply == len(fixture.Moves) {
				want := "go wtime 2853 btime 2070 winc 0 binc 0 movestogo 1"
				if goLine := clockSearchCommand(white, black, 0, toGo); goLine != want ||
					!flagged || row.ElapsedMs != 3622 || remaining != -769 || renewal != 0 {
					t.Fatalf("unexpected move-80 result: %s, %+v", goLine, row)
				}
				t.Logf("153 clock rows replayed; move 80 White: %s; charged %d ms; bank %d ms; flag=%v; renewal %d ms",
					want, row.ElapsedMs, remaining, flagged, renewal)
				break
			}
			*bank = remaining + renewal
		}
		move, err := engine.ParseUCIMove(pos, fixture.Moves[ply])
		if err != nil {
			t.Fatalf("ply %d: %v", ply+1, err)
		}
		if _, _, _, ok := pos.GameMakeMove(move); !ok {
			t.Fatalf("ply %d: illegal move %s", ply+1, fixture.Moves[ply])
		}
	}
}

func TestRepeatingGraceThreshold(t *testing.T) {
	for _, tt := range []struct {
		charged, remaining int
		flagged            bool
	}{
		{2853, 0, false},
		{3153, -300, false},
		{3154, -301, true},
	} {
		t.Run(fmt.Sprint(tt.charged), func(t *testing.T) {
			if remaining, flagged := clockAfterCharge(2853, tt.charged); remaining != tt.remaining || flagged != tt.flagged {
				t.Fatalf("remaining=%d flagged=%v, want %d %v", remaining, flagged, tt.remaining, tt.flagged)
			}
		})
	}
}
