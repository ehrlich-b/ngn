package engine

import (
	"os"
	"testing"
)

// Starting the engine must not create or grow a file beside the executable.
func TestAudit12CrashLogOpensOnlyOnACrash(t *testing.T) {
	handler := NewCrashHandler()
	if handler.logFile != nil {
		t.Fatalf("a new crash handler already holds %v", handler.logFile.Name())
	}
	func() {
		defer handler.SafeRecover("audit12", nil)
		panic("audit12 test panic")
	}()
	if handler.logFile == nil {
		t.Fatal("a panic opened no log")
	}
	if handler.logFile != os.Stderr {
		data, err := os.ReadFile(handler.logFile.Name())
		if err != nil || len(data) == 0 {
			t.Fatalf("log after a panic: %d bytes, %v", len(data), err)
		}
	}
}
