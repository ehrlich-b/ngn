package engine

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	v2QuietMiddlegame = "position fen r1bq1rk1/pp2bppp/2n1pn2/2pp4/3P4/2PBPN2/PP1N1PPP/R1BQK2R w KQ - 0 8"
	v2MateInOne       = "position fen r1bqkb1r/pppp1ppp/2n2n2/4p2Q/2B1P3/8/PPPP1PPP/RNB1K1NR w KQkq - 4 4"
)

func TestUCIV2RootSearch(t *testing.T) {
	for _, tc := range []struct {
		name, position, goArgs string
		multiPV, depth, lines  int
		allowed                []string
		mate, twoThreads       bool
		wantFallback           bool
	}{
		{
			name: "SearchMoves", position: "position startpos",
			goArgs: "depth 9 searchmoves a2a3 h2h3", depth: 9, lines: 1,
			allowed: []string{"a2a3", "h2h3"},
		},
		{
			name: "MultiPV", position: v2QuietMiddlegame,
			goArgs: "depth 10", multiPV: 3, depth: 10, lines: 3,
		},
		{
			name: "Mate", position: v2MateInOne,
			goArgs: "depth 4", multiPV: 3, depth: 4, lines: 3, mate: true,
		},
		{
			name: "FewerLegalMoves", position: "position fen 7k/8/8/8/8/8/2b5/K7 w - - 0 1",
			goArgs: "depth 3", multiPV: 64, depth: 3, lines: 2,
			allowed: []string{"a1a2", "a1b2"},
		},
		{
			name: "ThreadsAndSearchMoves", position: "position startpos",
			goArgs: "searchmoves a2a3 illegal h2h3 a2a3 e7e5 depth 6", multiPV: 2, depth: 6, lines: 2,
			allowed: []string{"a2a3", "h2h3"}, twoThreads: true,
		},
		{
			name: "IllegalSearchMoves", position: "position startpos",
			goArgs: "searchmoves a2a5 e7e5 depth 3", depth: 3, lines: 1, wantFallback: true,
		},
		{
			name: "EmptySearchMoves", position: "position startpos",
			goArgs: "searchmoves depth 3", depth: 3, lines: 1, wantFallback: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			uci := newThreadsTestUCI(t)
			var out bytes.Buffer
			if tc.multiPV > 0 {
				uci.handleCommand(fmt.Sprintf("setoption name MultiPV value %d", tc.multiPV), &out)
			}
			if tc.twoThreads {
				uci.handleCommand("setoption name Threads value 2", &out)
				out.Reset()
			}
			uci.handleCommand(tc.position, &out)
			session := startThreadsTestSearch(t, uci, strings.Fields(tc.goArgs), &out)
			waitUCIChannel(t, session.done, "v2 root search")
			output := out.String()
			if tc.twoThreads && !strings.Contains(output, "info string threads configured 2 effective 2") {
				t.Fatalf("expected two active threads:\n%s", output)
			}
			fellBack := strings.Contains(output, "info string searchmoves contains no legal moves; searching all moves")
			if fellBack != tc.wantFallback {
				t.Fatalf("searchmoves fallback = %t, want %t:\n%s", fellBack, tc.wantFallback, output)
			}

			var best string
			for _, line := range strings.Split(output, "\n") {
				if move, ok := strings.CutPrefix(line, "bestmove "); ok {
					if best != "" {
						t.Fatalf("duplicate bestmove:\n%s", output)
					}
					best = move
				}
			}
			if tc.allowed != nil && !slices.Contains(tc.allowed, best) {
				t.Fatalf("restricted bestmove %q is outside %v:\n%s", best, tc.allowed, output)
			}
			depth, rank, priorScore := 0, 0, 0
			firstMove := ""
			seen := make(map[string]bool)
			for _, line := range strings.Split(output, "\n") {
				if !strings.HasPrefix(line, "info depth ") {
					continue
				}
				fields := strings.Fields(line)
				lineDepth, _ := strconv.Atoi(fields[2])
				rankAt, scoreAt, pvAt := slices.Index(fields, "multipv"), slices.Index(fields, "score"), slices.Index(fields, "pv")
				if rankAt < 0 || rankAt+1 >= len(fields) || scoreAt < 0 || scoreAt+2 >= len(fields) || pvAt < 0 || pvAt+1 >= len(fields) {
					t.Fatalf("missing ranked PV or score: %s", line)
				}
				if lineDepth != depth {
					if lineDepth != depth+1 || (depth > 0 && rank != tc.lines) {
						t.Fatalf("incomplete or skipped depth:\n%s", output)
					}
					depth, rank = lineDepth, 0
					clear(seen)
				}
				lineRank, err := strconv.Atoi(fields[rankAt+1])
				if err != nil || lineRank != rank+1 {
					t.Fatalf("rank %d followed by %q: %s", rank, fields[rankAt+1], line)
				}
				rank = lineRank
				score, err := strconv.Atoi(fields[scoreAt+2])
				if err != nil {
					t.Fatalf("invalid score: %s", line)
				}
				if fields[scoreAt+1] == "mate" {
					if score > 0 {
						score = MATE_VALUE - score
					} else {
						score = -MATE_VALUE - score
					}
				}
				pv := fields[pvAt+1:]
				if (rank > 1 && score > priorScore) || seen[pv[0]] || (tc.allowed != nil && !slices.Contains(tc.allowed, pv[0])) {
					t.Fatalf("incorrect PV ranking or root move: %s", line)
				}
				seen[pv[0]], priorScore = true, score
				if rank == 1 {
					firstMove = pv[0]
					if tc.mate && (firstMove != "h5f7" || fields[scoreAt+1] != "mate" || fields[scoreAt+2] != "1") {
						t.Fatalf("line 1 missed mate in one: %s", line)
					}
				}
				pos := uci.position.Copy()
				for _, text := range pv {
					move, err := ParseUCIMove(pos, text)
					if err != nil {
						t.Fatalf("illegal PV move %s: %s", text, line)
					}
					pos.MakeMove(move)
				}
				if depth == tc.depth {
					t.Log(line)
				}
			}
			if depth != tc.depth || rank != tc.lines || best != firstMove {
				t.Fatalf("depth=%d lines=%d bestmove=%q first PV move=%q:\n%s", depth, rank, best, firstMove, output)
			}
			t.Logf("bestmove %s", best)
		})
	}
}

func TestUCIV2MultiPVOption(t *testing.T) {
	uci := newThreadsTestUCI(t)
	var out bytes.Buffer
	uci.handleCommand("uci", &out)
	if !strings.Contains(out.String(), "option name MultiPV type spin default 1 min 1 max 64\n") {
		t.Fatal("missing MultiPV spin option")
	}
	for _, value := range []string{"2", "0", "65", "bad"} {
		uci.handleCommand("setoption name mUlTiPv value "+value, &out)
	}
	uci.handleCommand("ucinewgame", &out)
	uci.handleCommand("position startpos", &out)
	session := startThreadsTestSearch(t, uci, []string{"depth", "1"}, &out)
	waitUCIChannel(t, session.done, "MultiPV option search")
	if got := strings.Count(out.String(), "info depth 1 "); got != 2 {
		t.Fatalf("expected the valid setting to persist, got %d lines:\n%s", got, out.String())
	}
}

func TestUCIV2DefaultReportsActualNodeCapAfterCompletedDepths(t *testing.T) {
	uci := newThreadsTestUCI(t)
	var out bytes.Buffer
	uci.handleCommand(v2QuietMiddlegame, &out)
	session := startThreadsTestSearch(t, uci, []string{"nodes", "50000"}, &out)
	waitUCIChannel(t, session.done, "node-budget search")
	output := out.String()
	lastDepth := strings.LastIndex(output, "info depth ")
	const total = "info nodes 50000\n"
	capReport := strings.Index(output, total)
	if lastDepth < 0 || capReport <= lastDepth || strings.Count(output, "info nodes ") != 1 ||
		!strings.HasPrefix(output[capReport+len(total):], "bestmove ") {
		t.Fatalf("expected one actual node count between the last completed depth and bestmove:\n%s", output)
	}
	if lastLine := strings.SplitN(output[lastDepth:], "\n", 2)[0]; !strings.Contains(lastLine, " multipv 1 ") {
		t.Fatalf("expected a rank-one completed depth before the final node count: %s", lastLine)
	}
}

func TestUCIV2SearchMovesFallbackBeforeFirstDepth(t *testing.T) {
	uci := newThreadsTestUCI(t)
	var out bytes.Buffer
	uci.handleCommand("position startpos", &out)
	uci.handleCommand("setoption name OwnBook value true", &out)
	uci.handleCommand("setoption name MultiPV value 2", &out)
	session := startThreadsTestSearch(t, uci, strings.Fields("nodes 1 searchmoves h2h3 a2a3"), &out)
	waitUCIChannel(t, session.done, "node-limited restricted search")
	output := out.String()
	if (!strings.Contains(output, "bestmove h2h3\n") && !strings.Contains(output, "bestmove a2a3\n")) ||
		strings.Contains(output, "info depth ") || !strings.Contains(output, "info nodes 1\n") {
		t.Fatalf("interrupted depth must use a restricted fallback and report no ranked lines:\n%s", output)
	}
}

func TestUCIV2ClockedForcedReplyCap(t *testing.T) {
	uci := newThreadsTestUCI(t)
	var out bytes.Buffer
	uci.handleCommand("setoption name MultiPV value 2", &out)
	for _, tc := range []struct {
		name, position, restriction, move string
		wantDepth                         int
	}{
		{"Restricted", "position startpos", " searchmoves e2e4", "e2e4", 6},
		{"Forced", "position fen " + v2ForcedReplyFEN, "", "h1h2", 4},
		{"ForcedRestricted", "position fen " + v2ForcedReplyFEN, " searchmoves h1h2", "h1h2", 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out.Reset()
			uci.handleCommand(tc.position, &out)
			const clock = "wtime 60000 btime 60000 movestogo 10 depth 6"
			session := startThreadsTestSearch(t, uci, strings.Fields(clock+tc.restriction), &out)
			waitUCIChannel(t, session.done, "clocked root search")

			depth := 0
			output := out.String()
			for _, line := range strings.Split(output, "\n") {
				if strings.HasPrefix(line, "info depth ") {
					fields := strings.Fields(line)
					lineDepth, err := strconv.Atoi(fields[2])
					if err != nil || lineDepth != depth+1 || !strings.Contains(line, " multipv 1 ") ||
						!strings.Contains(line+" ", " pv "+tc.move+" ") {
						t.Fatalf("unexpected ranked PV: %s", line)
					}
					depth = lineDepth
				}
			}
			t.Log(output)
			if depth != tc.wantDepth || strings.Count(output, "bestmove ") != 1 ||
				!strings.HasSuffix(output, "bestmove "+tc.move+"\n") {
				t.Fatalf("expected depth %d and bestmove %s, got depth %d", tc.wantDepth, tc.move, depth)
			}
		})
	}
}
