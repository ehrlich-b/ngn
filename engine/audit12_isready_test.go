package engine

import (
	"testing"
)

// Every GUI sends isready; the table must be there before the clock starts.
func TestAudit12IsReadyAllocatesTheTable(t *testing.T) {
	e := NewUCIEngine()
	w := &audit12Writer{}
	audit12Do(t, e, w, "uci")
	audit12Do(t, e, w, "isready")
	audit12Do(t, e, w, "position startpos")
	before := e.searcher.tt
	if before == nil {
		t.Fatal("no table after isready: the first go would allocate it on the clock")
	}
	audit12Do(t, e, w, "go depth 3")
	audit12Idle(t, e)
	if e.searcher.tt != before {
		t.Error("the first go replaced the table")
	}
}
