package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSPRTMoveHang(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test helper uses POSIX SIGQUIT and a shell launcher")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("NGN_HANG_TEST_EXE", exe)
	t.Setenv("GOTRACEBACK", "none")

	for _, mode := range []string{"healthy", "hung"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			pgnPath := filepath.Join(dir, "games.pgn")
			closeLog, err := openMatchLog(pgnPath)
			if err != nil {
				t.Fatal(err)
			}
			defer closeLog()

			launcher := func(role, mode string) string {
				t.Helper()
				path := filepath.Join(dir, role)
				script := `#!/bin/sh
if [ -e "$0.started" ]; then
    NGN_HANG_TEST_MODE=healthy
else
    : > "$0.started"
    NGN_HANG_TEST_MODE=` + mode + `
fi
export NGN_HANG_TEST_MODE
exec "$NGN_HANG_TEST_EXE" -test.run=^TestHangEngineHelper$
`
				if err := os.WriteFile(path, []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
				return path
			}
			runSPRT(runConfig{
				pgnPath: pgnPath, newPath: launcher("new", "healthy"), basePath: launcher("base", mode),
				tcTimeMs: 1000, maxMoves: 3, gameTimeout: 45,
				maxGames: 2, minGames: 3, concurrency: 1,
			}, [][]string{{"e2e4"}})
			pgn, err := os.ReadFile(pgnPath)
			if err != nil {
				t.Fatal(err)
			}
			draw := "[Result \"1/2-1/2\"]\n[Termination \"max-moves\"]\n[TimeControl \"1+0\"]\n\n1. e4 e5 2. Nf3 1/2-1/2\n"
			secondGame := "[Round \"1.2\"]\n[White \"base\"]\n[Black \"candidate\"]\n" + draw
			if !strings.Contains(string(pgn), secondGame) {
				t.Fatalf("game 2 did not finish with both engines playing legal moves:\n%s", pgn)
			}

			tracePath := filepath.Join(dir, "hang-G1-base.txt")
			trace, err := os.ReadFile(tracePath)
			if mode == "healthy" {
				if strings.Count(string(pgn), draw) != 2 {
					t.Fatalf("healthy games did not both draw:\n%s", pgn)
				}
				if !os.IsNotExist(err) {
					t.Fatalf("healthy game created trace (read error: %v)", err)
				}
				return
			}
			if !strings.Contains(string(pgn), "[Result \"1-0\"]\n[Termination \"engine-error\"]") {
				t.Fatalf("game 1 did not retain the engine-error win:\n%s", pgn)
			}
			stackStart := strings.Index(string(trace), "\ngoroutine ")
			if err != nil || stackStart < 0 || !strings.Contains(string(trace), "GOTRACEBACK=all") {
				t.Fatalf("missing Go traceback in %s: %v\n%s", tracePath, err, trace)
			}
			log, err := os.ReadFile(filepath.Join(dir, "match.log"))
			if err != nil {
				t.Fatal(err)
			}
			want := `side=base game=1 opening=["e2e4"] moves=[e2e4] white_ms=1000 black_ms=`
			_, clock, found := strings.Cut(string(log), want)
			var blackMS int
			if _, err := fmt.Sscan(clock, &blackMS); !found || err != nil || blackMS > -30000 {
				t.Fatalf("missing hang context or stale black clock in match.log:\n%s", log)
			}
			stackLine, _, _ := strings.Cut(string(trace[stackStart+1:]), "\n")
			t.Logf("%s: %s\n%s", filepath.Base(tracePath), stackLine, log)
		})
	}
}

func TestHangEngineHelper(t *testing.T) {
	mode := os.Getenv("NGN_HANG_TEST_MODE")
	if mode == "" {
		return
	}
	in := bufio.NewScanner(os.Stdin)
	nextMove := "e7e5"
	for in.Scan() {
		switch line := in.Text(); {
		case line == "uci":
			fmt.Println("uciok")
		case line == "isready":
			fmt.Println("readyok")
		case strings.HasPrefix(line, "position "):
			nextMove = "e7e5"
			if strings.HasSuffix(line, " e7e5") {
				nextMove = "g1f3"
			}
		case line == "go movetime 200":
			fmt.Println("bestmove e2e4")
		case strings.HasPrefix(line, "go ") && mode == "hung":
			fmt.Fprintln(os.Stderr, "GOTRACEBACK="+os.Getenv("GOTRACEBACK"))
		case strings.HasPrefix(line, "go "):
			fmt.Println("bestmove " + nextMove)
		case line == "quit":
			return
		}
	}
}
