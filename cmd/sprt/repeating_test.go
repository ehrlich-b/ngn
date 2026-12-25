package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ehrlich-b/ngn/internal/uci"
)

func TestRepeatingWatchdogAndPGN(t *testing.T) {
	// Include every renewal in the 400-ply upper bound. Use int64 before
	// multiplication so accepted clocks remain safe on signed 32-bit hosts.
	for _, period := range []int{1, 2, 40, 1000} {
		cfg := runConfig{tcTimeMs: 30000, tcMoves: period, maxMoves: 400}
		want := max(4*time.Duration(2*(1+(200+period-1)/period)*30000)*time.Millisecond+time.Minute, 3*time.Minute)
		if got := watchdogDeadline(cfg); got != want {
			t.Fatalf("period%d: %v != %v", period, got, want)
		}
	}
	var out bytes.Buffer
	if err := writeGamePGN(&out, gameOutcome{
		game:  spec{newIsWhite: true, opening: []string{"e2e4"}},
		moves: []string{"e2e4", "e7e5"},
		res:   uci.GameResult{Res: uci.Draw, Reason: "max-moves"},
	}, runConfig{tcTimeMs: 30000, tcMoves: 40}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `[TimeControl "40/30"]`) ||
		!strings.Contains(out.String(), `[OpeningPlies "1"]`) ||
		!strings.Contains(out.String(), "1. e4 e5 1/2-1/2") {
		t.Fatal(out.String())
	}
}

func TestInvalidRepeatingCLINeverLaunches(t *testing.T) {
	if os.Getenv("NGN_BAD_TC_HELPER") == "1" {
		flag.CommandLine = flag.NewFlagSet("sprt", flag.ExitOnError)
		os.Args = append([]string{"sprt"}, os.Args[3:]...)
		main()
		return
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "launched")
	binary := filepath.Join(dir, "fake")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []string{"0/30", "40/30+1", "40/NaN", "40/86400.000000000001", "1/86400", "3/32000", strings.Repeat("9", 400) + "/30"} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestInvalidRepeatingCLINeverLaunches$", "--", "-tc", tc, "-new", binary, "-base", binary, "-maxmoves", "400")
		cmd.Env = append(os.Environ(), "NGN_BAD_TC_HELPER=1")
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "bad time control") {
			t.Fatalf("%q: err=%v output=%s", tc, err, out)
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("invalid clock launched engine")
	}
}

func TestRepeatingCLIWritesClockSidecars(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake engine uses a POSIX shell")
	}
	if os.Getenv("NGN_REPEATING_CLI_HELPER") == "1" {
		flag.CommandLine = flag.NewFlagSet("sprt", flag.ExitOnError)
		os.Args = append([]string{"sprt"}, os.Args[3:]...)
		main()
		return
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "fake")
	script := `#!/bin/sh
while IFS= read -r line; do
  case "$line" in
    uci) printf 'uciok\n' ;;
    isready) printf 'readyok\n' ;;
    ucinewgame) count=0 ;;
    "setoption name Role value "*) role=${line##* } ;;
    "go movetime 200") printf 'bestmove e2e4\n' ;;
    "go wtime "*)
      count=$((count + 1))
      case "$role:$count" in
        white:1) move=a1a2 ;;
        white:2) move=a2a3 ;;
        white:3) move=a3a4 ;;
        black:1|black:3) move=h8h7 ;;
        black:2) move=h7h8 ;;
        *) exit 2 ;;
      esac
      printf 'info depth 1 time 0 score cp 0\nbestmove %s\n' "$move" ;;
    quit) exit 0 ;;
  esac
done
`
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	openings := filepath.Join(dir, "openings.txt")
	if err := os.WriteFile(openings, []byte("7k/8/8/8/8/8/6K1/R7 w - - 0 39\n"), 0600); err != nil {
		t.Fatal(err)
	}
	pgn := filepath.Join(dir, "games.pgn")
	trace := filepath.Join(dir, "trace.jsonl.gz")
	cmd := exec.Command(os.Args[0], "-test.run=^TestRepeatingCLIWritesClockSidecars$", "--",
		"-tc", "40/60", "-new", binary, "-base", binary, "-openings", openings,
		"-newoption", "Role=white", "-baseoption", "Role=black", "-maxgames", "1",
		"-maxmoves", "6", "-pgn", pgn, "-clocktrace", trace,
		"-clock-game-prefix", "synthetic", "-allow-slow-build", "-noretries", "-lowpower=false", "-gametimeout", "5")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "NGN_REPEATING_CLI_HELPER=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fake SPRT: %v\n%s", err, output)
	}
	pgnBytes, err := os.ReadFile(pgn)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(pgnBytes, []byte(`[TimeControl "40/60"]`)) ||
		!bytes.Contains(pgnBytes, []byte(`[OpeningPlies "0"]`)) ||
		!bytes.Contains(pgnBytes, []byte(`[Termination "max-moves"]`)) {
		t.Fatalf("unexpected PGN: %s", pgnBytes)
	}
	file, err := os.Open(trace)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	compressed, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer compressed.Close()
	sidecar, err := os.Open(filepath.Join(dir, "games.clock.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer sidecar.Close()
	traces, clocks := json.NewDecoder(compressed), json.NewDecoder(sidecar)
	for i, toGo := range []int{2, 2, 1, 1, 40, 40} {
		var trace uci.ClockTrace
		if err := traces.Decode(&trace); err != nil {
			t.Fatalf("trace row %d: %v", i+1, err)
		}
		var row clockRecord
		if err := clocks.Decode(&row); err != nil {
			t.Fatalf("sidecar row %d: %v", i+1, err)
		}
		grant := 0
		if toGo == 1 {
			grant = 60000
		}
		bank := trace.BlackMs
		if row.Side == "white" {
			bank = trace.WhiteMs
		}
		wantGo := fmt.Sprintf("go wtime %d btime %d winc 0 binc 0 movestogo %d", trace.WhiteMs, trace.BlackMs, toGo)
		if trace.Move != 39+i/2 || trace.Side != row.Side || trace.MovesToGo != toGo || row.MovesToGo != toGo ||
			trace.RenewalMs != grant || row.RenewalMS != grant || trace.AfterMs != bank-row.ChargedMS+grant ||
			trace.ElapsedMs != row.ChargedMS || trace.RemainingMs != row.BankAfterChargeMS ||
			row.GoCommand != wantGo || row.GameID != "synthetic/1.1" || row.Ply != i+1 ||
			row.BestMoveNS < row.GoNS || trace.Flag || trace.Error != "" {
			t.Fatalf("row %d: trace %+v, clock %+v", i+1, trace, row)
		}
	}
	if traces.Decode(new(uci.ClockTrace)) != io.EOF || clocks.Decode(new(clockRecord)) != io.EOF {
		t.Fatal("unexpected extra trace or sidecar rows")
	}
}
