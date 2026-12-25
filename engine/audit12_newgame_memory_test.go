package engine

import (
	"runtime"
	"runtime/debug"
	"testing"
)

var audit12Garbage [][]byte

// With a 1 GB hash table on the Go heap the next collection is not due until the
// heap doubles, so ucinewgame has to collect what the last game left behind.
func TestAudit12NewGameCollectsGarbage(t *testing.T) {
	e := NewUCIEngine()
	w := &audit12Writer{}
	audit12Do(t, e, w, "uci")
	audit12Do(t, e, w, "isready")
	audit12Do(t, e, w, "ucinewgame")                 // the table exists from here on
	defer debug.SetGCPercent(debug.SetGCPercent(-1)) // only an explicit collection counts
	runtime.GC()
	var before, grown, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := 0; i < 64; i++ {
		audit12Garbage = append(audit12Garbage, make([]byte, 1<<20))
	}
	runtime.ReadMemStats(&grown)
	audit12Garbage = nil
	audit12Do(t, e, w, "ucinewgame")
	runtime.ReadMemStats(&after)
	if grown.HeapAlloc < before.HeapAlloc+48<<20 {
		t.Fatalf("test made no garbage: %d then %d", before.HeapAlloc, grown.HeapAlloc)
	}
	if after.HeapAlloc > before.HeapAlloc+16<<20 {
		t.Fatalf("heap %d MB before the garbage, %d MB with it, %d MB after ucinewgame", before.HeapAlloc>>20, grown.HeapAlloc>>20, after.HeapAlloc>>20)
	}
}
