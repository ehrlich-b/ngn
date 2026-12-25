package uci

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/ehrlich-b/ngn/engine"
)

func TestRepeatingControlValidation(t *testing.T) {
	for _, text := range []string{"40/30", "1/0.001", "1000/86400", "60+0.6", "86400+3600", "0.0019+0"} {
		if _, err := ParseTimeControl(text, 400); err != nil {
			t.Errorf("%s: %v", text, err)
		}
	}
	for _, text := range []string{"0/30", "-40/30", "40/0", "40/NaN", "40/Inf", "40/30+1", "40/30/2", "40.0/30", "40/30\n", " 40/30", "40/1e3", "40/86400.000000000001", "40/0.000999999999", "1001/30", "1/86400", strings.Repeat("9", 400) + "/30", "40/" + strings.Repeat("9", 400), "40/30.0000000000001", "1+3600.000000000001"} {
		if _, err := ParseTimeControl(text, 400); err == nil {
			t.Errorf("accepted %q", text)
		}
	}
	for _, plies := range []int{0, -1, 401, int(^uint(0) >> 1)} {
		if _, err := ParseTimeControl("40/30", plies); err == nil {
			t.Errorf("accepted cap %d", plies)
		}
	}
}

func TestRepeatingBankBoundIncludesInitialFENPhase(t *testing.T) {
	// At fullmove 3 of a three-move period, 200 searched moves can
	// receive 67 renewals plus the initial bank. Floor division counted 67
	// banks total and accepted 2,176,000,000ms on signed 32-bit hosts.
	if _, err := ParseTimeControl("3/32000", 400); err == nil {
		t.Fatal("accepted bank overflowing after an early FEN renewal")
	}
	if _, err := ParseTimeControl("3/31000", 400); err != nil {
		t.Fatal(err)
	}
}

// A complete fake transcript exercises the production game loop and the actual
// commands sent to each side, with legal nonrepeating moves through move 82.
func TestRepeatingTranscriptTwoRenewals(t *testing.T) {
	var white, black []string
	found := false
	for seed := int64(1); seed < 100 && !found; seed++ {
		rng := rand.New(rand.NewSource(seed))
		pos, _ := engine.ParseFEN(StartFEN)
		white, black = nil, nil
		for ply := 0; ply < 164; ply++ {
			legal := engine.GenerateLegalMoves(pos)
			if len(legal) == 0 || pos.IsFIDEDrawRule() {
				break
			}
			m := legal[rng.Intn(len(legal))]
			text := m.ToString()
			if pos.Turn() == engine.White {
				white = append(white, text)
			} else {
				black = append(black, text)
			}
			if _, _, _, ok := pos.GameMakeMove(m); !ok {
				t.Fatal("generated illegal move")
			}
		}
		found = len(white) == 82 && len(black) == 82 && !pos.IsFIDEDrawRule()
	}
	if !found {
		t.Fatal("no legal fixture")
	}
	var wout, bout bytes.Buffer
	makeEngine := func(moves []string, out io.Writer) *Engine {
		lines := "readyok\n"
		for _, m := range moves {
			lines += "bestmove " + m + "\n"
		}
		return &Engine{stdin: bufio.NewWriter(out), stdout: bufio.NewScanner(strings.NewReader(lines))}
	}
	var traces []ClockTrace
	got := PlayGame(makeEngine(white, &wout), makeEngine(black, &bout), nil, true, GameConfig{TCTimeMs: 60000, TCMoves: 40, MaxMoves: 164, Trace: func(c ClockTrace) { traces = append(traces, c) }})
	if got.Reason != "max-moves" || len(traces) != 164 {
		t.Fatalf("%+v traces=%d", got, len(traces))
	}
	banks := map[string]int{"white": 60000, "black": 60000}
	for i, c := range traces {
		move := i/2 + 1
		wantGo := 40 - (move-1)%40
		renewal := 0
		if move%40 == 0 {
			renewal = 60000
		}
		side := "white"
		if i%2 != 0 {
			side = "black"
		}
		if c.Side != side || c.Move != move || c.MovesToGo != wantGo || c.RenewalMs != renewal || c.RemainingMs != banks[c.Side]-c.ElapsedMs || c.AfterMs != c.RemainingMs+renewal || c.Flag {
			t.Fatalf("ply %d: %+v banks=%v", i, c, banks)
		}
		if c.WhiteMs != banks["white"] || c.BlackMs != banks["black"] {
			t.Fatalf("opponent renewed early at %d: %+v %v", i, c, banks)
		}
		banks[c.Side] = c.AfterMs
	}
	t.Log("40/60 replay: both sides returned all 82 bestmoves, with independent 60000 ms grants at moves 40 and 80")
	for side, out := range []*bytes.Buffer{&wout, &bout} {
		var commands []string
		for _, line := range strings.Split(out.String(), "\n") {
			if strings.HasPrefix(line, "go ") {
				commands = append(commands, line)
			}
		}
		if len(commands) != 82 {
			t.Fatalf("go count %d", len(commands))
		}
		for i, line := range commands {
			row := traces[2*i+side]
			want := fmt.Sprintf("go wtime %d btime %d winc 0 binc 0 movestogo %d",
				row.WhiteMs, row.BlackMs, 40-i%40)
			if line != want {
				t.Fatalf("%s move %d: %q, want %q", row.Side, i+1, line, want)
			}
		}
	}
}

type delayedMove struct{ done bool }

func (r *delayedMove) Read(p []byte) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	r.done = true
	time.Sleep(320 * time.Millisecond)
	return copy(p, "bestmove a1a2\n"), nil
}

func TestRepeatingFlagsBeforeRenewalAtBoundaries(t *testing.T) {
	for _, move := range []int{39, 40, 41, 79, 80, 81} {
		for _, side := range []string{"w", "b"} {
			t.Run(fmt.Sprintf("%s%d", side, move), func(t *testing.T) {
				delayed := &Engine{stdin: bufio.NewWriter(io.Discard), stdout: bufio.NewScanner(io.MultiReader(strings.NewReader("readyok\n"), &delayedMove{}))}
				other := scriptedEngine()
				white, black := delayed, other
				if side == "b" {
					white, black = other, delayed
				}
				var trace ClockTrace
				fen := fmt.Sprintf("7k/8/8/8/8/8/6K1/R7 %s - - 0 %d", side, move)
				got := PlayGame(white, black, []string{fen}, true, GameConfig{TCTimeMs: 1, TCMoves: 40, MaxMoves: 2, Trace: func(c ClockTrace) { trace = c }})
				if got.Reason != "time-forfeit" || !trace.Flag || trace.RenewalMs != 0 || trace.MovesToGo != 40-(move-1)%40 || trace.RemainingMs >= -300 {
					t.Fatalf("%+v %+v", got, trace)
				}
			})
		}
	}
}

func TestRepeatingBookPhaseAndFENBlack(t *testing.T) {
	var traces []ClockTrace
	PlayGame(scriptedEngine("g1f3"), scriptedEngine("e7e5"), []string{"e2e4"}, true, GameConfig{TCTimeMs: 1000, TCMoves: 40, MaxMoves: 3, Trace: func(c ClockTrace) { traces = append(traces, c) }})
	if len(traces) != 2 || traces[0].Side != "black" || traces[0].MovesToGo != 40 || traces[1].MovesToGo != 39 {
		t.Fatal(traces)
	}
	traces = nil
	PlayGame(scriptedEngine("a1a2"), scriptedEngine("h8h7"), []string{"7k/8/8/8/8/8/6K1/R7 b - - 0 40"}, true, GameConfig{TCTimeMs: 1000, TCMoves: 40, MaxMoves: 2, Trace: func(c ClockTrace) { traces = append(traces, c) }})
	if len(traces) != 2 || traces[0].MovesToGo != 1 || traces[0].RenewalMs != 1000 || traces[1].MovesToGo != 40 {
		t.Fatal(traces)
	}
}

func TestRepeatingMissingBestmoveCannotRenew(t *testing.T) {
	engine := &Engine{
		stdin:  bufio.NewWriter(io.Discard),
		stdout: bufio.NewScanner(strings.NewReader("readyok\ninfo depth 1 time 0\n")),
	}
	var traces []ClockTrace
	fen := "7k/8/8/8/8/8/6K1/R7 w - - 0 40"
	got := PlayGame(engine, scriptedEngine(), []string{fen}, true, GameConfig{
		TCTimeMs: 60000, TCMoves: 40, MaxMoves: 2,
		Trace: func(row ClockTrace) { traces = append(traces, row) },
	})
	if got != (GameResult{Loss, "engine-error"}) || len(traces) != 1 || traces[0].Error == "" ||
		traces[0].MovesToGo != 1 || traces[0].RenewalMs != 0 || traces[0].AfterMs != traces[0].RemainingMs {
		t.Fatalf("missing bestmove: result=%+v traces=%+v", got, traces)
	}
}
