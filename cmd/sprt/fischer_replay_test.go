package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ehrlich-b/ngn/engine"
	"github.com/ehrlich-b/ngn/internal/uci"
)

func TestSavedFischerSidecarByteIdentity(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake engine uses a POSIX shell")
	}
	const fixture = "testdata/fischer-60-plus-0.6"
	recorded, err := os.ReadFile(fixture + ".clock.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	pgn, err := os.ReadFile(fixture + ".pgn")
	if err != nil {
		t.Fatal(err)
	}
	blocks := strings.Split(strings.TrimSpace(string(pgn)), "\n\n")
	if len(blocks) != 4 {
		t.Fatal("expected two PGN games")
	}

	dir := t.TempDir()
	out, err := openClockLog(filepath.Join(dir, "games.pgn"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if out != nil {
			_ = out.Close()
		}
	})
	epoch := time.Unix(0, 0)
	cfg := runConfig{
		clockGamePrefix: "RodentV1.2/001", newPath: "/bin/ngn", basePath: "/bin/rodent_v",
		tcTimeMs: 60000, tcIncMs: 600,
	}
	// The historical first game continued after 66.Nxf1 left K+N vs K.
	// Compare every recorded byte up to that capture and all of game two.
	const deadPly = 131
	var expected bytes.Buffer
	rows := make(map[string][]clockRecord)
	scanner := bufio.NewScanner(bytes.NewReader(recorded))
	lines := 0
	for scanner.Scan() {
		var row clockRecord
		if err := json.Unmarshal(scanner.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		rows[row.GameID] = append(rows[row.GameID], row)
		if row.GameID != cfg.clockGamePrefix+"/1.1" || row.Ply <= deadPly {
			expected.Write(scanner.Bytes())
			expected.WriteByte('\n')
		}
		lines++
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if lines != 274 || len(rows) != 2 {
		t.Fatalf("incomplete recording: %d rows across %d games", lines, len(rows))
	}

	for i, want := range []uci.GameResult{{Res: uci.Draw, Reason: "insufficient-material"}, {Res: uci.Loss, Reason: "checkmate"}} {
		const bookPlies = 6
		game := gameOutcome{game: spec{newIsWhite: i == 0}}
		moves := fischerPGNMoves(t, blocks[2*i+1])
		recording := rows[cfg.clockGamePrefix+"/"+game.round()]
		if len(moves) != bookPlies+len(recording) {
			t.Fatalf("round %s: %d PGN plies with %d searches", game.round(), len(moves), len(recording))
		}

		var times []int64
		var white, black strings.Builder
		for j, row := range recording {
			// Use recorded go-to-bestmove timestamps as the simulated wall
			// interval. PlayGame derives the charge and the next bank from it.
			times = append(times, row.GoNS, row.GoNS, row.BestMoveNS, row.BestMoveNS)
			side := &white
			if (bookPlies+j)%2 != 0 {
				side = &black
			}
			info := int64(-1)
			if row.InfoTimeMS != nil {
				info = *row.InfoTimeMS
			}
			fmt.Fprintf(side, "%d %s\n", info, moves[bookPlies+j])
		}
		newEng, baseEng := fischerReplayEngine(t, white.String()), fischerReplayEngine(t, black.String())
		if !game.game.newIsWhite {
			newEng, baseEng = baseEng, newEng
		}
		got := uci.PlayGame(newEng, baseEng, moves[:bookPlies], game.game.newIsWhite, uci.GameConfig{
			TCTimeMs: cfg.tcTimeMs, TCIncMs: cfg.tcIncMs, MaxMoves: 400,
			ClockOut: &game.clock, MovesOut: &game.moves,
			ClockNow: func() time.Time {
				if len(times) == 0 {
					t.Fatal("unexpected clock read after the recorded searches")
				}
				at := times[0]
				times = times[1:]
				return epoch.Add(time.Duration(at))
			},
		})
		unused := 0
		if i == 0 {
			unused = 4 * (len(moves) - deadPly)
			moves = moves[:deadPly]
		}
		if got != want || len(times) != unused || !slices.Equal(game.moves, moves) {
			t.Fatalf("round %s: got %+v, want %+v, %d timestamps and %d/%d plies", game.round(), got, want,
				len(times), len(game.moves), len(moves))
		}
		if err := out.writeGame(epoch, game, cfg); err != nil {
			t.Fatal(err)
		}
	}

	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	out = nil
	replayed, err := os.ReadFile(filepath.Join(dir, "games.clock.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	saved := expected.Bytes()
	if !bytes.Equal(saved, replayed) {
		want, got := bytes.Split(saved, []byte("\n")), bytes.Split(replayed, []byte("\n"))
		for i := 0; i < min(len(want), len(got)); i++ {
			if !bytes.Equal(want[i], got[i]) {
				t.Fatalf("sidecar row %d differs\nwant %s\n got %s", i+1, want[i], got[i])
			}
		}
		t.Fatalf("sidecar length differs: saved=%d replayed=%d", len(saved), len(replayed))
	}
	t.Logf("60+0.6 recorded sidecar: %d rows and %d bytes replayed through PlayGame byte-identically", bytes.Count(saved, []byte("\n")), len(saved))
}

func fischerPGNMoves(t *testing.T, movetext string) []string {
	t.Helper()
	pos, err := engine.ParseFEN(uci.StartFEN)
	if err != nil {
		t.Fatal(err)
	}
	var moves []string
	tokens := strings.Fields(movetext)
	for _, san := range tokens[:len(tokens)-1] { // Last token is the PGN result.
		if strings.HasSuffix(san, ".") {
			continue
		}
		matched := false
		for _, move := range engine.GenerateLegalMoves(pos) {
			if engine.MoveToSAN(move, pos) == san {
				if _, _, _, ok := pos.GameMakeMove(move); !ok {
					t.Fatalf("illegal PGN move %s at ply %d", san, len(moves)+1)
				}
				moves = append(moves, move.ToString())
				matched = true
				break
			}
		}
		if !matched {
			t.Fatalf("unrecognized PGN move %s at ply %d", san, len(moves)+1)
		}
	}
	return moves
}

func fischerReplayEngine(t *testing.T, responses string) *uci.Engine {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake")
	script := `#!/bin/sh
exec 3<<'MOVES'
` + responses + `MOVES
while IFS= read -r line; do
  case "$line" in
    uci) printf 'uciok\n' ;;
    isready) printf 'readyok\n' ;;
    "go movetime 200") printf 'bestmove e2e4\n' ;;
    "go "*)
      read -r info move <&3 || exit 2
      if [ "$info" -ge 0 ]; then printf 'info time %s\n' "$info"; fi
      printf 'bestmove %s\n' "$move" ;;
    quit) exit 0 ;;
  esac
done
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	eng := uci.StartWithOptionsOnce(path, "fischer-replay", false, nil)
	if eng == nil {
		t.Fatal("fake engine failed to start")
	}
	t.Cleanup(func() { uci.Stop(eng) })
	return eng
}
