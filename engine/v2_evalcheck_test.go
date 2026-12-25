//go:build ngn_evalcheck

package engine

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestV2EvalCheckMismatch(t *testing.T) {
	e, pos := ngp2EvalPostWorker(t, ngp2RookEndgame)
	s, info := new(v2State), &SearchInfo{evaluator: e}
	var out bytes.Buffer
	info.rootSearch.startV2EvalCheck(&out)
	moves := GenerateLegalMoves(pos)
	move := moves[0]
	for _, candidate := range moves {
		if v2EvalMoveClass(e.nnue.network, candidate) == v2EvalQuiet {
			move = candidate
			break
		}
	}
	transition := e.mustPrepareMove(pos, move)
	ep, state, clock, legal := pos.MakeMove(move)
	if !legal {
		t.Fatal("generated an illegal move")
	}
	e.mustPushMadeMove(pos, transition, move, state, ep, clock)
	s.fr(1).move = move
	class := v2EvalMoveClass(e.nnue.network, move)
	s.checkedStaticEval(pos, info)

	// Corrupt a lane unused by the affine head, then an unused PSQT bucket.
	// Either defect must count even if the resulting score is unchanged.
	if !e.nnue.network.compactInput {
		t.Fatal("fixture must use compact frames")
	}
	acc := e.nnue.frames[1].compact
	acc[len(acc)-1]++
	s.checkedStaticEval(pos, info)
	acc[len(acc)-1]--
	psqt := &e.nnue.psqtStack[e.nnue.frames[1].slot]
	psqt[0][(e.nnue.network.bucket(pos)+1)%ngp2Buckets]++
	s.checkedStaticEval(pos, info)
	psqt[0][(e.nnue.network.bucket(pos)+1)%ngp2Buckets]--
	info.checkV2Eval(s, pos, e.searchStaticEval(pos)+1)
	s.checkedStaticEval(pos, info)

	info.rootSearch.reportV2EvalCheck(&out)
	report := out.String()
	for _, want := range []string{
		"type=" + v2EvalClassNames[class], "fen=\"" + GenerateFEN(pos) + "\"",
		"path=\"" + move.ToString() + "\"", "eval-incremental=", "eval-refresh=",
		"ft-incremental=", "ft-refresh=", v2EvalClassNames[class] + "=5/3", "total-mismatches=3",
	} {
		if !strings.Contains(report, want) {
			t.Fatalf("missing %q in %s", want, report)
		}
	}
	if strings.Count(report, "ngp2check mismatch") != 1 {
		t.Fatalf("expected exactly one diagnostic: %s", report)
	}
	t.Log(report)
}

func TestV2EvalCheckUCI(t *testing.T) {
	uci := newThreadsTestUCI(t)
	net := filepath.Join(t.TempDir(), "test.nnue")
	if err := os.WriteFile(net, ngp2TestFile(), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	uci.handleCommand("setoption name Threads value 2", &out)
	uci.handleCommand("setoption name EvalFile value "+net, &out)
	uci.handleCommand("setoption name UseNNUE value true", &out)
	if strings.Contains(out.String(), "info string error") {
		t.Fatal(out.String())
	}

	for _, position := range []string{"position startpos", "position fen 7k/6Q1/6K1/8/8/8/8/8 b - - 0 1"} {
		out.Reset()
		uci.handleCommand(position, &out)
		session := startThreadsTestSearch(t, uci, []string{"depth", "3"}, &out)
		waitUCIChannel(t, session.done, "NGP2 parity search")
		report := out.String()
		if strings.Count(report, "ngp2check counts") != 1 ||
			!strings.Contains(report, "total-mismatches=0\nbestmove ") {
			t.Fatalf("expected one summary immediately before bestmove: %s", report)
		}
		if position == "position startpos" {
			if strings.Contains(report, " quiet=0/0") ||
				!strings.Contains(report, "threads configured 2 effective 2") {
				t.Fatalf("missing two-thread search checks: %s", report)
			}
		} else if !strings.Contains(report, "root=0/0 quiet=0/0 capture=0/0") {
			t.Fatalf("terminal go carried over prior counts: %s", report)
		}
		t.Log(report)
	}
}
