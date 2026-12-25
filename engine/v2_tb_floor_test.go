package engine

import (
	"os"
	"testing"

	"github.com/ehrlich-b/ngn/internal/syzygy"
)

// openTestTables opens the 3-5-piece tables named by SYZYGY_TEST_TABLES.
func openTestTables(t *testing.T) syzygyOptions {
	t.Helper()
	dir := os.Getenv("SYZYGY_TEST_TABLES")
	if dir == "" {
		t.Skip("requires the 3–5-piece tables")
	}
	tables := syzygy.Open(dir)
	t.Cleanup(tables.Close)
	return syzygyOptions{tables: tables, probeDepth: 1, probeLimit: 5, rule50: true}
}

// A tablebase win sets a floor at a PV node before any move is searched. The floor must not let move pruning
// skip every move and report a stalemate (or, in check, a mate against the winning side).
func TestV2TablebaseFloorSearchesAMove(t *testing.T) {
	options := openTestTables(t)
	const ply = 1
	for _, tc := range []struct{ name, fen string }{
		{"quiet", "4k3/8/8/8/8/8/1Q6/K7 w - - 0 1"},
		{"rook and pawn", "8/8/8/4k3/8/8/3PK3/7R w - - 0 1"},
		{"black to move", "7r/3pk3/8/8/4K3/8/8/8 b - - 0 1"},
		// Every evasion loses material by exchange count, so all of them used to be skipped.
		{"in check", "3QR3/8/8/8/8/2k5/8/2K2r2 w - - 0 1"},
	} {
		for depth := 1; depth <= 8; depth++ {
			pos, info := newProbcutContractStateForFEN(t, tc.fen, depth)
			info.rootSearch.syzygy = options
			floor, bound, ok := options.probeNode(pos, depth, ply)
			if !ok || bound != LowerBound {
				t.Fatalf("%s: not a tablebase win", tc.name)
			}
			s := info.history.v2state()
			s.prepare(info)
			got := s.search(pos, info, depth, ply, -v2Inf, v2Inf, false)
			if got < floor {
				t.Errorf("%s, depth %d: scored %d, below the tablebase win %d", tc.name, depth, got, floor)
			}
		}
	}
}
