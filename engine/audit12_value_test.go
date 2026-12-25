package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A path with two spaces in a row must reach the option unchanged.
func TestAudit12PathOptionKeepsItsSpaces(t *testing.T) {
	e := NewUCIEngine()
	e.debugMode = true
	w := &audit12Writer{}
	dir := filepath.Join(t.TempDir(), "two  spaces")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	audit12Do(t, e, w, "setoption name SyzygyPath value "+dir)
	if !strings.Contains(w.String(), "info string option set: SyzygyPath = "+dir+"\n") {
		t.Errorf("SyzygyPath changed on the way in:\n%q\nwant %q", w.String(), dir)
	}
}

func TestAudit12ClampedHashIsReported(t *testing.T) {
	e := NewUCIEngine()
	w := &audit12Writer{}
	audit12Do(t, e, w, "setoption name Hash value 4096")
	if !strings.Contains(w.String(), "info string Hash 4096") {
		t.Errorf("Hash 4096 was clamped to %d without a word: %q", e.searcher.HashSize(), w.String())
	}
}
