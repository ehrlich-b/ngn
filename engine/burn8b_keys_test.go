package engine

import (
	"os"
	"testing"

	"github.com/ehrlich-b/ngn/internal/syzygy"
)

// Two move orders that reach the same position with different fifty-move counters should share a hash entry. The base
// splits them in every position, however many men are left, as soon as a tablebase folder is set.
func TestBurnTablesKeepTranspositions(t *testing.T) {
	dir := os.Getenv("SYZYGY_TEST_TABLES")
	if dir == "" {
		t.Skip("requires the 3–5-piece tables")
	}
	burnOption(t, "V2_TBPlainKey")
	tables := syzygy.Open(dir)
	defer tables.Close()
	play := func(moves ...string) *Position {
		pos := n3cPosition(t, "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1")
		for _, m := range moves {
			pos.MakeMove(adapterLegalMove(t, pos, m))
		}
		return pos
	}
	early, late := play("e2e3", "g8f6", "g1f3", "e7e6"), play("g1f3", "e7e6", "e2e3", "g8f6")
	if early.Hash() != late.Hash() || early.HalfMoveClock == late.HalfMoveClock {
		t.Fatalf("not a transposition with different counters: %s and %s", GenerateFEN(early), GenerateFEN(late))
	}
	_, info := newProbcutContractStateForFEN(t, "4k3/8/8/8/8/8/4P3/4K3 w - - 0 1", 4)
	s := info.history.v2state()
	s.prepare(info)
	if s.key(early.Hash(), early.HalfMoveClock) != s.key(late.Hash(), late.HalfMoveClock) {
		t.Fatal("the hash splits a transposition without tables")
	}
	info.rootSearch.syzygy = syzygyOptions{tables: tables, probeDepth: 1, probeLimit: 7, rule50: true}
	s.prepare(info)
	if s.key(early.Hash(), early.HalfMoveClock) != s.key(late.Hash(), late.HalfMoveClock) {
		t.Errorf("32 men on the board: with tables loaded, counters %d and %d use different hash entries", early.HalfMoveClock, late.HalfMoveClock)
	}
}
