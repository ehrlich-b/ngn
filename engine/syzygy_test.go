package engine

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ehrlich-b/ngn/internal/syzygy"
)

func TestSyzygyOptions(t *testing.T) {
	uci := NewUCIEngine()
	var output bytes.Buffer
	if uci.syzygy.active() {
		t.Error("the default search enables tablebases")
	}
	uci.handleSetOption(strings.Fields("name SyzygyProbeLimit value 3"), &output)
	uci.handleSetOption(strings.Fields("name SyzygyProbeDepth value 5"), &output)
	uci.handleSetOption(strings.Fields("name Syzygy50MoveRule value false"), &output)
	if o := uci.syzygy; o.probeLimit != 3 || o.probeDepth != 5 || o.rule50 {
		t.Fatalf("unexpected settings: %+v", o)
	}
}

func TestSyzygySearch(t *testing.T) {
	dir := os.Getenv("SYZYGY_TEST_TABLES")
	if dir == "" {
		t.Skip("requires the 3–5-piece tables")
	}
	tables := syzygy.Open(dir)
	defer tables.Close()
	options := syzygyOptions{tables: tables, probeDepth: 8, probeLimit: 5, rule50: true}

	pos, err := ParseFEN("4k3/8/8/8/8/8/1Q6/K7 w - - 0 1")
	if err != nil {
		t.Fatal(err)
	}
	score, bound, ok := options.probeNode(pos, 1, 3)
	if !ok || bound != LowerBound || score != tablebaseWin-3 || score >= MATE_IN_MAX {
		t.Fatalf("expected a win below mate, got %d %d %t", score, bound, ok)
	}
	info := &SearchInfo{rootSearch: rootSearchOptions{syzygy: options}}
	if got := info.v2ScoreFromTT(info.v2ScoreToTT(score, 3), 7); got != tablebaseWin-7 {
		t.Fatalf("TT returned %d after changing ply", got)
	}
	pos.HalfMoveClock = 1
	if _, _, ok := options.probeNode(pos, 8, 3); ok {
		t.Fatal("probed with a nonzero halfmove clock")
	}
	pos.HalfMoveClock = 0
	pos.SetTag(WhiteCanCastleKingSide)
	if _, _, ok := options.probeNode(pos, 8, 3); ok {
		t.Fatal("probed with castling rights")
	}
	pos.ClearTag(WhiteCanCastleKingSide)

	// Black can take a loose queen and draw. White must preserve its win.
	pos, err = ParseFEN("8/8/8/8/8/4k3/8/K2Q4 w - - 0 1")
	if err != nil {
		t.Fatal(err)
	}
	moves := GenerateLegalMoves(pos)
	filtered, rootScore, ok, hits := options.rankRoot(pos, moves)
	if !ok || rootScore != tablebaseWin || hits < 2 || len(filtered) >= len(moves) {
		t.Fatalf("ranked %d of %d moves, score %d, hits %d, ok %t", len(filtered), len(moves), rootScore, hits, ok)
	}
	// A WDL-only directory still removes every move that throws away the win.
	wdlDir := t.TempDir()
	wdlFile, err := os.ReadFile(filepath.Join(dir, "KQvK.rtbw"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wdlDir, "KQvK.rtbw"), wdlFile, 0600); err != nil {
		t.Fatal(err)
	}
	wdlOnly := syzygy.Open(wdlDir)
	defer wdlOnly.Close()
	fallback := options
	fallback.tables = wdlOnly
	fallbackMoves, fallbackScore, ok, _ := fallback.rankRoot(pos, moves)
	if !ok || len(fallbackMoves) >= len(moves) || fallbackScore != tablebaseWin {
		t.Fatalf("WDL fallback: %d moves, score %d, ok %t", len(fallbackMoves), fallbackScore, ok)
	}
	filtered = append(filtered, fallbackMoves...)
	for _, move := range filtered {
		ep, tag, clock, _ := pos.MakeMove(move)
		wdl, ok := tables.WDL(tablebasePosition(pos))
		pos.UnMakeMove(move, tag, ep, clock)
		if !ok || wdl != -2 {
			t.Errorf("root retained %v with child WDL %d, ok %t", move, wdl, ok)
		}
	}
}

func TestSyzygyUCIReportsHits(t *testing.T) {
	dir := os.Getenv("SYZYGY_TEST_TABLES")
	if dir == "" {
		t.Skip("requires the 3–5-piece tables")
	}
	uci := newThreadsTestUCI(t)
	var out bytes.Buffer
	t.Cleanup(func() { uci.handleQuit(&out) })
	uci.handleCommand("setoption name SyzygyPath value "+dir, &out)
	uci.handleCommand("setoption name Threads value 2", &out)
	uci.handleCommand("position fen 4k3/8/8/8/8/8/1Q6/K7 w - - 0 1", &out)
	session := startThreadsTestSearch(t, uci, strings.Fields("depth 4"), &out)
	waitUCIChannel(t, session.done, "tablebase search")
	if !strings.Contains(out.String(), "threads configured 2 effective 2") ||
		!strings.Contains(out.String(), " tbhits ") {
		t.Fatalf("expected two workers and tablebase hits:\n%s", out.String())
	}
	uci.handleCommand("setoption name SyzygyPath value <empty>", &out)
	out.Reset()
	session = startThreadsTestSearch(t, uci, strings.Fields("depth 4"), &out)
	waitUCIChannel(t, session.done, "tablebases disabled")
	if strings.Contains(out.String(), " tbhits ") || !strings.Contains(out.String(), "bestmove ") {
		t.Fatalf("expected a search with tablebases disabled:\n%s", out.String())
	}
}
