package engine

import (
	"bytes"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// audit12Writer records output and can run a hook inside the write of a bestmove line.
type audit12Writer struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	hook func()
	once sync.Once
}

func (w *audit12Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.buf.Write(p)
	w.mu.Unlock()
	if w.hook != nil && bytes.HasPrefix(p, []byte("bestmove ")) {
		w.once.Do(w.hook)
	}
	return len(p), nil
}

func (w *audit12Writer) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func (w *audit12Writer) count(prefix string) int {
	n := 0
	for _, line := range strings.Split(w.String(), "\n") {
		if strings.HasPrefix(line, prefix) {
			n++
		}
	}
	return n
}

func audit12Bestmoves(w *audit12Writer) []string {
	var moves []string
	for _, line := range strings.Split(w.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "bestmove "); ok {
			moves = append(moves, strings.Fields(rest)[0])
		}
	}
	return moves
}

// audit12Do runs one command and fails the test if it does not return.
func audit12Do(t *testing.T, e *UCIEngine, w *audit12Writer, command string) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.handleCommand(command, w)
	}()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		t.Fatalf("%q did not return", command)
	}
}

func audit12Idle(t *testing.T, e *UCIEngine) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for e.isSearching() {
		if time.Now().After(deadline) {
			t.Fatal("search did not end")
		}
		time.Sleep(time.Millisecond)
	}
}

func audit12Fields(s string) []string { return strings.Fields(s) }

func audit12Itoa(n int) string { return strconv.Itoa(n) }
