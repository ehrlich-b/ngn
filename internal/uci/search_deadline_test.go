package uci

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func silentEngine(t *testing.T, ignoresStop bool) (*Engine, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("test subprocess uses a POSIX shell")
	}
	path := filepath.Join(t.TempDir(), "commands")
	script := `printf 'readyok\n'
while IFS= read -r line; do
  printf '%s\n' "$line" >> "$1"
  case "$line" in
    'go fast') printf 'bestmove e2e4\n' ;;
    stop) if [ "$2" = false ]; then printf 'bestmove e2e4\n'; fi ;;
    quit) exit 0 ;;
  esac
done`
	cmd := exec.Command("sh", "-c", script, "fake-uci", path, map[bool]string{true: "true", false: "false"}[ignoresStop])
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// Bound the regression itself even with the old blocking implementation.
	failsafe := time.AfterFunc(3*time.Second, func() { _ = cmd.Process.Kill() })
	t.Cleanup(func() {
		failsafe.Stop()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	e := &Engine{cmd: cmd, stdin: bufio.NewWriter(stdin), stdout: bufio.NewScanner(stdout)}
	if !WaitFor(e, "readyok", time.Second) {
		t.Fatal("fake engine not ready")
	}
	return e, path
}

func TestSilentSearchReceivesStopAndCanSearchAgain(t *testing.T) {
	e, path := silentEngine(t, false)
	for i := 0; i < 2; i++ {
		start := time.Now()
		move, err := GetMoveChecked(e, "go silent", 2*time.Second, 40*time.Millisecond)
		if err != nil || move != "e2e4" || time.Since(start) > time.Second {
			t.Fatalf("silent search %d: move=%q err=%v elapsed=%s", i, move, err, time.Since(start))
		}
	}
	move, err := GetMoveChecked(e, "go fast", time.Second, 40*time.Millisecond)
	if err != nil || move != "e2e4" {
		t.Fatalf("fast search: %q %v", move, err)
	}
	time.Sleep(100 * time.Millisecond)
	commands, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(commands) != "go silent\nstop\ngo silent\nstop\ngo fast\n" {
		t.Fatalf("missing or stale stop: %q", commands)
	}
}

func TestSilentSearchHardDeadlineKillsUnresponsiveProcess(t *testing.T) {
	e, path := silentEngine(t, true)
	start := time.Now()
	move, err := GetMoveChecked(e, "go silent", 120*time.Millisecond, 40*time.Millisecond)
	if err == nil || move != "" || time.Since(start) > time.Second {
		t.Fatalf("hard deadline: move=%q err=%v elapsed=%s", move, err, time.Since(start))
	}
	commands, readErr := os.ReadFile(path)
	if readErr != nil || !strings.Contains(string(commands), "stop\n") {
		t.Fatalf("stop not sent before kill: %q %v", commands, readErr)
	}
}
