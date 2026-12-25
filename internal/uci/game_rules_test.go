package uci

import (
	"bufio"
	"io"
	"strings"
	"testing"
	"time"
)

func scriptedEngine(moves ...string) *Engine {
	lines := "readyok\n"
	for _, move := range moves {
		lines += "bestmove " + move + "\n"
	}
	return &Engine{stdin: bufio.NewWriter(io.Discard), stdout: bufio.NewScanner(strings.NewReader(lines))}
}

func TestPlayGameRejectsSearchErrorBeforeFallback(t *testing.T) {
	for _, newIsWhite := range []bool{true, false} {
		faulted := &Engine{
			stdin:  bufio.NewWriter(io.Discard),
			stdout: bufio.NewScanner(strings.NewReader("readyok\ninfo string error search session failed: fixture panic\nbestmove e2e4\n")),
		}
		newEng, baseEng, want := faulted, scriptedEngine(), Loss
		if !newIsWhite {
			newEng, baseEng, want = baseEng, newEng, Win
		}
		var played []string
		got := PlayGame(newEng, baseEng, nil, newIsWhite,
			GameConfig{TCTimeMs: 10000, MaxMoves: 1, MovesOut: &played})
		if got.Res != want || got.Reason != "search-error" || len(played) != 0 {
			t.Fatalf("newIsWhite=%v: faulted fallback was applied: result=%+v moves=%v", newIsWhite, got, played)
		}
	}
}

func TestPlayGameRejectsIllegalMove(t *testing.T) {
	var played []string
	got := PlayGame(scriptedEngine("a1a8"), scriptedEngine(), nil, true,
		GameConfig{NewDepth: 1, BaseDepth: 1, MaxMoves: 1, MovesOut: &played})
	if got.Res != Loss || got.Reason != "illegal-move" || len(played) != 0 {
		t.Fatalf("illegal rook jump was applied: result=%+v moves=%v", got, played)
	}
}

func TestPlayGameCountsInitialPositionOnce(t *testing.T) {
	for _, tc := range []struct {
		name       string
		max, plies int
		reason     string
	}{
		{"second occurrence continues", 5, 5, "max-moves"},
		{"third occurrence draws", 9, 8, "draw-rule"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var played []string
			got := PlayGame(scriptedEngine("g1f3", "f3g1", "g1f3", "f3g1", "e2e4"),
				scriptedEngine("g8f6", "f6g8", "g8f6", "f6g8"), nil, true,
				GameConfig{NewDepth: 1, BaseDepth: 1, MaxMoves: tc.max, MovesOut: &played})
			if got.Reason != tc.reason || len(played) != tc.plies {
				t.Fatalf("result=%+v plies=%d, want %s after %d plies", got, len(played), tc.reason, tc.plies)
			}
		})
	}
}

func TestPlayGameAllowsBlackEnPassantEvasion(t *testing.T) {
	var played []string
	got := PlayGame(scriptedEngine("e4d3"), scriptedEngine(),
		[]string{"2B5/8/8/2K1k3/3Pp3/8/8/5R2 b - d3 0 1"}, false,
		GameConfig{NewDepth: 1, BaseDepth: 1, MaxMoves: 1, MovesOut: &played})
	if got.Reason != "max-moves" || len(played) != 1 || played[0] != "e4d3" {
		t.Fatalf("legal check evasion was adjudicated as mate: result=%+v moves=%v", got, played)
	}
}

func TestFischerFlagGraceInPlayGame(t *testing.T) {
	for _, tc := range []struct {
		name   string
		charge time.Duration
		want   GameResult
		plies  int
	}{
		{"at grace", 1300 * time.Millisecond, GameResult{Draw, "max-moves"}, 1},
		{"past grace", 1301 * time.Millisecond, GameResult{Loss, "time-forfeit"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Unix(0, 0)
			times := []time.Time{start, start, start.Add(tc.charge), start.Add(tc.charge)}
			var moves []string
			var samples []MoveClock
			result := PlayGame(scriptedEngine("e2e4"), scriptedEngine(), nil, true, GameConfig{
				TCTimeMs: 1000, TCIncMs: 600, MaxMoves: 1, MovesOut: &moves, ClockOut: &samples,
				ClockNow: func() time.Time {
					at := times[0]
					times = times[1:]
					return at
				},
			})
			if result != tc.want || len(moves) != tc.plies || len(samples) != 1 ||
				samples[0].TimeForfeit != (tc.plies == 0) || samples[0].BankAfterChargeMS != 1000-int(tc.charge.Milliseconds()) {
				t.Fatalf("result=%+v moves=%v samples=%+v", result, moves, samples)
			}
		})
	}
}

func TestPlayGameInsufficientMaterial(t *testing.T) {
	for _, tc := range []struct {
		name, board string
		dead        bool
	}{
		{"bare kings", "7k/8/8/8/8/8/8/K7", true},
		{"one knight", "7k/8/8/8/8/8/8/K1N5", true},
		{"one bishop", "4b2k/8/8/8/8/8/8/K7", true},
		{"same color bishops", "5b1k/8/8/8/8/8/8/K1B5", true},
		{"two knights", "7k/8/8/8/8/8/8/K1NN4", false},
		{"opposite color bishops", "4b2k/8/8/8/8/8/8/K1B5", false},
		{"pawn", "7k/8/8/8/8/8/2P5/K7", false},
		{"rook", "7k/8/8/8/8/8/8/K1R5", false},
		{"queen", "7k/8/8/8/8/8/8/K1Q5", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var commands strings.Builder
			white := scriptedEngine("a1a2")
			white.stdin = bufio.NewWriter(&commands)
			got := PlayGame(white, scriptedEngine(), []string{tc.board + " w - - 0 1"}, true,
				GameConfig{NewDepth: 1, MaxMoves: 1})
			want := GameResult{Draw, "max-moves"}
			if tc.dead {
				want = GameResult{Draw, "insufficient-material"}
			}
			if got != want || strings.Contains(commands.String(), "go ") == tc.dead {
				t.Fatalf("result=%+v want=%+v commands=%q", got, want, commands.String())
			}
		})
	}
}

func TestInsufficientMaterialPrecedesAdjudication(t *testing.T) {
	white := scriptedEngine()
	white.stdout = bufio.NewScanner(strings.NewReader("readyok\ninfo depth 1 score cp 0\nbestmove a1a2\n"))
	got := PlayGame(white, scriptedEngine(), []string{"7k/8/8/8/8/8/r7/K7 w - - 0 1"}, true,
		GameConfig{NewDepth: 1, MaxMoves: 1, Adj: AdjConfig{DrawScore: 1, DrawPlies: 1}})
	if got != (GameResult{Draw, "insufficient-material"}) {
		t.Fatalf("last capture got %+v", got)
	}
}

func TestInsufficientMaterialStopsBeforeNullReply(t *testing.T) {
	var commands strings.Builder
	black := scriptedEngine("0000")
	black.stdin = bufio.NewWriter(&commands)
	var played []string
	got := PlayGame(scriptedEngine("a1a2"), black, []string{"7k/8/8/8/8/8/r7/K7 w - - 0 1"}, true,
		GameConfig{NewDepth: 1, BaseDepth: 1, MaxMoves: 2, MovesOut: &played})
	if got != (GameResult{Draw, "insufficient-material"}) || len(played) != 1 || played[0] != "a1a2" ||
		strings.Contains(commands.String(), "go ") {
		t.Fatalf("result=%+v moves=%v black commands=%q", got, played, commands.String())
	}
}
