package uci

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

const hangTraceWait = 3 * time.Second
const stderrLimit = 1 << 20

type engineDiagnostics struct {
	mu     sync.Mutex // serializes the watchdog kill with SIGQUIT collection
	exited chan struct{}
	stderr stderrCapture
}

type stderrCapture struct {
	mu   sync.Mutex
	tail bytes.Buffer
}

func (s *stderrCapture) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(p) >= stderrLimit {
		s.tail.Reset()
		s.tail.Write(p[len(p)-stderrLimit:])
	} else {
		s.tail.Next(max(0, s.tail.Len()+len(p)-stderrLimit))
		s.tail.Write(p)
	}
	return len(p), nil
}

func (s *stderrCapture) snapshot() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return bytes.Clone(s.tail.Bytes())
}

func startProcess(cmd *exec.Cmd) (*Engine, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	// Unlike Cmd.StdoutPipe, this reader stays open when Wait reaps the
	// process, so buffered bestmoves can still be read after an ordinary exit.
	stdout, childStdout, err := os.Pipe()
	if err != nil {
		stdin.Close()
		return nil, err
	}
	defer childStdout.Close()
	diag := &engineDiagnostics{exited: make(chan struct{})}
	cmd.Stdout = childStdout
	cmd.Stderr = &diag.stderr
	cmd.WaitDelay = hangTraceWait
	// The value at the end wins if the caller already set GOTRACEBACK.
	cmd.Env = append(cmd.Environ(), "GOTRACEBACK=all")
	if err := cmd.Start(); err != nil {
		stdin.Close()
		stdout.Close()
		return nil, err
	}
	go func() {
		cmd.Wait()
		close(diag.exited)
	}()
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	return &Engine{cmd: cmd, stdin: bufio.NewWriter(stdin), stdout: scanner, output: stdout, diag: diag}, nil
}

// WriteHangTrace signals the engine, then saves its recent stderr even if it
// exited early, ignored SIGQUIT, or generated no traceback.
func (e *Engine) WriteHangTrace(path string) error {
	e.diag.mu.Lock()
	defer e.diag.mu.Unlock()
	err := e.cmd.Process.Signal(syscall.SIGQUIT)
	if err == nil {
		select {
		case <-e.diag.exited:
		case <-time.After(hangTraceWait):
		}
	} else if errors.Is(err, os.ErrProcessDone) {
		err = nil
	}
	return errors.Join(err, os.WriteFile(path, e.diag.stderr.snapshot(), 0644))
}

// Kill terminates the subprocess without writing to its stdin, which might
// currently be blocked in the game goroutine when the watchdog trips.
func Kill(e *Engine) {
	if e == nil {
		return
	}
	e.diag.mu.Lock()
	defer e.diag.mu.Unlock()
	e.cmd.Process.Kill()
	e.output.Close()
}
