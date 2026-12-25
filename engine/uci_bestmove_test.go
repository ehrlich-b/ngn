package engine

import (
	"io"
	"strings"
	"testing"
	"time"
)

const uciBestMoveMateFEN = "r1bqkb1r/pppp1ppp/2n2n2/4p2Q/2B1P3/8/PPPP1PPP/RNB1K1NR w KQkq - 4 4"
const uciBestMoveMiddlegameFEN = "r1bq1rk1/pp2bppp/2n1pn2/2pp4/3P4/2PBPN2/PP1N1PPP/R1BQK2R w KQ - 0 8"

type uciBestMoveOutput struct {
	bestMoves chan string
	mate      chan struct{}
	onDepth   func()
}

func newUCIBestMoveOutput() *uciBestMoveOutput {
	return &uciBestMoveOutput{bestMoves: make(chan string, 2), mate: make(chan struct{}, 1)}
}

func (out *uciBestMoveOutput) Write(p []byte) (int, error) {
	line := strings.TrimSpace(string(p))
	switch {
	case strings.HasPrefix(line, "bestmove "):
		select {
		case out.bestMoves <- line:
		default:
		}
	case strings.HasPrefix(line, "info depth "):
		if strings.Contains(line, " score mate 1 ") {
			select {
			case out.mate <- struct{}{}:
			default:
			}
		}
		if out.onDepth != nil {
			out.onDepth()
		}
	}
	return len(p), nil
}

func (out *uciBestMoveOutput) assertHeld(t *testing.T, duration time.Duration) {
	t.Helper()
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case move := <-out.bestMoves:
		t.Fatalf("premature %s", move)
	case <-timer.C:
	}
}

func (out *uciBestMoveOutput) awaitBestMove(t *testing.T, deadline time.Duration) string {
	t.Helper()
	timer := time.NewTimer(deadline)
	defer timer.Stop()
	select {
	case move := <-out.bestMoves:
		return move
	case <-timer.C:
		t.Fatalf("no bestmove within %v", deadline)
		return ""
	}
}

func (out *uciBestMoveOutput) assertNoBestMove(t *testing.T) {
	t.Helper()
	select {
	case move := <-out.bestMoves:
		t.Fatalf("unexpected %s", move)
	default:
	}
}

func startUCIBestMoveTest(t *testing.T, fen string, args ...string) (*UCIEngine, *uciSearchSession, *uciBestMoveOutput) {
	t.Helper()
	uci := newThreadsTestUCI(t)
	t.Cleanup(func() { uci.handleQuit(io.Discard) })
	uci.handleCommand("position fen "+fen, io.Discard)
	out := newUCIBestMoveOutput()
	session := startThreadsTestSearch(t, uci, args, out)
	if session == nil {
		t.Fatal("go did not publish a search session")
	}
	return uci, session, out
}

func TestUCIBestMoveInfiniteMate(t *testing.T) {
	uci, session, out := startUCIBestMoveTest(t, uciBestMoveMateFEN, "infinite")
	uci.handleCommand("ponderhit", io.Discard)
	out.assertHeld(t, time.Second)
	select {
	case <-out.mate:
	default:
		t.Fatal("search had not reported mate during the hold")
	}

	stopDone := make(chan struct{})
	go callThreadsTestCommand(stopDone, func() { uci.handleCommand("stop", io.Discard) })
	if got := out.awaitBestMove(t, 100*time.Millisecond); got != "bestmove h5f7" {
		t.Fatalf("stop returned %q, want bestmove h5f7", got)
	}
	waitUCIChannel(t, stopDone, "stop join")
	assertThreadsTestSearchJoined(t, uci, session, "stop")
	out.assertNoBestMove(t)
}

func TestUCIBestMovePonderStop(t *testing.T) {
	uci, session, out := startUCIBestMoveTest(t, uciBestMoveMiddlegameFEN, "ponder", "wtime", "5000", "btime", "5000")
	out.assertHeld(t, 800*time.Millisecond)
	stopDone := make(chan struct{})
	go callThreadsTestCommand(stopDone, func() { uci.handleCommand("stop", io.Discard) })
	out.awaitBestMove(t, 100*time.Millisecond)
	waitUCIChannel(t, stopDone, "ponder stop join")
	assertThreadsTestSearchJoined(t, uci, session, "ponder stop")
	out.assertNoBestMove(t)
}

func TestUCIBestMovePonderHit(t *testing.T) {
	uci, session, out := startUCIBestMoveTest(t, uciBestMoveMateFEN, "ponder", "wtime", "5000", "btime", "5000")
	waitUCIChannel(t, out.mate, "ponder mate info")
	out.assertHeld(t, 30*time.Millisecond)
	uci.handleCommand("ponderhit", io.Discard)
	uci.handleCommand("ponderhit", io.Discard)
	if got := out.awaitBestMove(t, time.Second); got != "bestmove h5f7" {
		t.Fatalf("ponderhit returned %q, want bestmove h5f7", got)
	}
	waitUCIChannel(t, session.done, "ponderhit completion")
	if !session.timeManager.startTime.Equal(session.receivedAt) {
		t.Fatalf("ponderhit changed the search clock from its go receipt time")
	}
	out.assertNoBestMove(t)
}

func TestUCIBestMovePonderHitWhileSearching(t *testing.T) {
	uci := newThreadsTestUCI(t)
	t.Cleanup(func() { uci.handleQuit(io.Discard) })
	uci.handleCommand("position fen "+uciBestMoveMiddlegameFEN, io.Discard)
	firstDepth, blockFirstDepth, releaseFirstDepth := newUCISetupGate(t)
	nextDepth := make(chan struct{}, 1)
	out := newUCIBestMoveOutput()
	first := true
	out.onDepth = func() {
		if first {
			first = false
			blockFirstDepth()
			return
		}
		select {
		case nextDepth <- struct{}{}:
		default:
		}
	}
	args := []string{"ponder", "wtime", "60000", "btime", "60000"}
	session := startThreadsTestSearch(t, uci, args, out)
	waitUCIChannel(t, firstDepth, "first ponder depth")
	hitDone := make(chan struct{})
	go callThreadsTestCommand(hitDone, func() { uci.handleCommand("ponderhit", io.Discard) })
	waitUCIChannel(t, hitDone, "active ponderhit command")
	if session.isCancelled() {
		t.Fatal("ponderhit cancelled the active search")
	}
	releaseFirstDepth()
	select {
	case <-nextDepth:
	case move := <-out.bestMoves:
		t.Fatalf("active ponderhit returned %s before another depth", move)
	case <-time.After(time.Second):
		t.Fatal("search did not report another depth after active ponderhit")
	}
	uci.handleCommand("stop", io.Discard)
	out.awaitBestMove(t, time.Second)
	assertThreadsTestSearchJoined(t, uci, session, "stop after active ponderhit")
	out.assertNoBestMove(t)

	// An earlier hit must not release the result of a subsequent ponder search.
	uci.handleCommand("position fen "+uciBestMoveMateFEN, io.Discard)
	nextOut := newUCIBestMoveOutput()
	nextSession := startThreadsTestSearch(t, uci, args, nextOut)
	waitUCIChannel(t, nextOut.mate, "next ponder mate info")
	nextOut.assertHeld(t, 30*time.Millisecond)
	uci.handleCommand("ponderhit", io.Discard)
	if got := nextOut.awaitBestMove(t, time.Second); got != "bestmove h5f7" {
		t.Fatalf("next ponderhit returned %q, want bestmove h5f7", got)
	}
	waitUCIChannel(t, nextSession.done, "next ponderhit completion")
	nextOut.assertNoBestMove(t)
}

func TestUCIBestMoveOrdinarySearch(t *testing.T) {
	for _, test := range []struct {
		name string
		args []string
	}{
		{"depth", []string{"depth", "8"}},
		{"nodes", []string{"nodes", "50000"}},
		{"clock", []string{"wtime", "5000", "btime", "5000"}},
		{"movetime", []string{"movetime", "250"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			uci, held, out := startUCIBestMoveTest(t, uciBestMoveMateFEN, "infinite")
			waitUCIChannel(t, out.mate, "infinite mate info")
			out.assertHeld(t, 30*time.Millisecond)
			uci.handleCommand("stop", io.Discard)
			if got := out.awaitBestMove(t, time.Second); got != "bestmove h5f7" {
				t.Fatalf("stop returned %q, want bestmove h5f7", got)
			}
			assertThreadsTestSearchJoined(t, uci, held, "stop before ordinary search")
			out.assertNoBestMove(t)

			uci.handleCommand("position fen "+uciBestMoveMiddlegameFEN, io.Discard)
			session := startThreadsTestSearch(t, uci, test.args, out)
			out.awaitBestMove(t, 2*time.Second)
			waitUCIChannel(t, session.done, "ordinary search completion")
			out.assertNoBestMove(t)
		})
	}
}

func TestUCIBestMoveHeldInfiniteShutdown(t *testing.T) {
	for _, end := range []string{"quit", "EOF"} {
		t.Run(end, func(t *testing.T) {
			uci := newThreadsTestUCI(t)
			joining := observeThreadsTestJoin(uci)
			entered, blockSetup, releaseSetup := newUCISetupGate(t)
			uci.copyPosition = func(pos *Position) *Position {
				blockSetup()
				return pos.Copy()
			}
			reader, writer := io.Pipe()
			out := newUCIBestMoveOutput()
			runDone := make(chan struct{})
			go callThreadsTestCommand(runDone, func() { uci.Run(reader, out) })
			t.Cleanup(func() {
				releaseSetup()
				_ = writer.Close()
				_ = reader.Close()
				waitUCIChannel(t, runDone, "Run cleanup")
			})
			if _, err := io.WriteString(writer, "position fen "+uciBestMoveMateFEN+"\ngo infinite\n"); err != nil {
				t.Fatal(err)
			}
			waitUCIChannel(t, entered, "infinite search setup")
			uci.lifecycleMu.Lock()
			session := uci.activeSearch
			uci.lifecycleMu.Unlock()
			releaseSetup()
			waitUCIChannel(t, out.mate, "mate info")
			out.assertHeld(t, 30*time.Millisecond)

			if end == "quit" {
				if _, err := io.WriteString(writer, "quit\n"); err != nil {
					t.Fatal(err)
				}
			} else if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			select {
			case join := <-joining:
				if join.session != session || join.done != session.done {
					t.Fatalf("%s joined a different search", end)
				}
			case <-time.After(time.Second):
				t.Fatalf("%s did not join the held search", end)
			}
			waitUCIChannel(t, runDone, end+" Run completion")
			assertThreadsTestSearchJoined(t, uci, session, end)
			out.assertNoBestMove(t)
		})
	}
}
