package engine

import (
	"bytes"
	"io"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"
	"testing"
	"time"
)

func newThreadsTestUCI(t *testing.T) *UCIEngine {
	t.Helper()
	uci := NewUCIEngine()
	searcher, err := NewSearchEngineWithHash(1)
	if err != nil {
		t.Fatal(err)
	}
	uci.searcher = searcher
	uci.position, err = ParseFEN("7k/8/8/8/3Q4/8/8/K7 w - - 0 1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		uci.lifecycleMu.Lock()
		active, state := uci.activeSearch, uci.searchState
		uci.lifecycleMu.Unlock()
		if active != nil {
			t.Errorf("%s: cleanup found activeSearch = %p (search state %v)", t.Name(), active, state)
			uci.joinSearch(true)
		}
	})
	return uci
}

func startThreadsTestSearch(t *testing.T, uci *UCIEngine, args []string, output io.Writer) *uciSearchSession {
	t.Helper()
	entered, blockSetup, releaseSetup := newUCISetupGate(t)
	uci.copyPosition = func(pos *Position) *Position {
		blockSetup()
		return pos.Copy()
	}
	uci.handleGo(args, output)
	waitUCIChannel(t, entered, "Threads search setup")
	// The coordinator cannot finish and clear activeSearch until setup resumes.
	uci.lifecycleMu.Lock()
	session := uci.activeSearch
	uci.lifecycleMu.Unlock()
	releaseSetup()
	return session
}

type threadsTestJoin struct {
	session  *uciSearchSession
	done     <-chan struct{}
	location string
}

func observeThreadsTestJoin(uci *UCIEngine) <-chan threadsTestJoin {
	joining := make(chan threadsTestJoin, 1)
	uci.beforeSearchDone = func(session *uciSearchSession, done <-chan struct{}) {
		// The caller of observeSearchDone is the receive expression itself.
		_, file, line, ok := runtime.Caller(2)
		join := threadsTestJoin{session: session, done: done}
		if ok {
			join.location = file + ":" + strconv.Itoa(line)
		}
		// The observer must also allow a cleanup join after a failed test.
		select {
		case joining <- join:
		default:
		}
	}
	return joining
}

func waitForThreadsTestJoin(t *testing.T, uci *UCIEngine, session *uciSearchSession, joining <-chan threadsTestJoin, callerDone <-chan struct{}, release func(), caller string) {
	t.Helper()
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	var join threadsTestJoin
	select {
	case join = <-joining:
	case <-callerDone:
		t.Fatalf("%s returned before join", caller)
	case <-timeout.C:
		t.Fatalf("timed out waiting for %s to reach the join", caller)
	}
	if join.session != session {
		t.Fatalf("%s tried to join a different search session", caller)
	}
	if join.done != session.done {
		t.Fatalf("%s tried to join on a channel other than session.done", caller)
	}
	if join.location == "" {
		t.Fatalf("%s could not identify the session.done receive", caller)
	}
	waitUCIChannel(t, session.cancelled, caller+" cancellation")
	// Keep the search gated until the caller parks in the actual receive.
	// A running or runnable caller can still return without waiting.
	var profile bytes.Buffer
	for {
		select {
		case <-callerDone:
			t.Fatalf("%s returned before join", caller)
		case <-timeout.C:
			t.Fatalf("timed out waiting for %s to block in the join", caller)
		default:
		}
		profile.Reset()
		if err := pprof.Lookup("goroutine").WriteTo(&profile, 2); err != nil {
			t.Fatal(err)
		}
		if location := threadsTestParkedReceive(profile.String()); location != "" {
			if location != join.location {
				t.Fatalf("%s blocked at %s, want session.done receive at %s", caller, location, join.location)
			}
			break
		}
		runtime.Gosched()
	}
	release()
	waitUCIChannel(t, callerDone, caller+" return")
	assertThreadsTestSearchJoined(t, uci, session, caller)
}

func assertThreadsTestSearchJoined(t *testing.T, uci *UCIEngine, session *uciSearchSession, caller string) {
	t.Helper()
	uci.lifecycleMu.Lock()
	defer uci.lifecycleMu.Unlock()
	if uci.activeSearch != nil {
		t.Fatalf("%s returned with activeSearch = %p, want nil", caller, uci.activeSearch)
	}
	if uci.searchState != uciSearchIdle {
		t.Fatalf("%s returned with search state %v, want idle", caller, uci.searchState)
	}
	select {
	case <-session.done:
	default:
		t.Fatalf("%s returned with session.done open", caller)
	}
}

func threadsTestParkedReceive(snapshot string) string {
	for _, stack := range strings.Split(snapshot, "\n\n") {
		state, frames, _ := strings.Cut(stack, "\n")
		if strings.HasSuffix(state, " [chan receive]:") &&
			strings.HasPrefix(frames, "github.com/ehrlich-b/ngn/engine.(*UCIEngine).waitSearchDone(") &&
			strings.Contains(frames, "\ngithub.com/ehrlich-b/ngn/engine.callThreadsTestCommand(") {
			_, frames, _ = strings.Cut(frames, "\n")
			location, _, _ := strings.Cut(frames, "\n")
			location, _, _ = strings.Cut(strings.TrimPrefix(location, "\t"), " +0x")
			return location
		}
	}
	return ""
}

func callThreadsTestCommand(done chan<- struct{}, command func()) {
	defer close(done)
	command()
}

func runThreadsTestCommandWithActiveHelper(t *testing.T, uci *UCIEngine, output io.Writer, command func(io.Writer), caller string) {
	t.Helper()
	entered, blockHelper, releaseHelper := newUCISetupGate(t)
	uci.searcher.smpHooks = &smpSearchHooks{workerStarted: func(worker int) {
		if worker == 1 {
			blockHelper()
		}
	}}
	uci.handleGo([]string{"infinite"}, output)
	waitUCIChannel(t, entered, "Threads search helper")
	uci.lifecycleMu.Lock()
	session, state := uci.activeSearch, uci.searchState
	uci.lifecycleMu.Unlock()
	if session == nil || state != uciSearchRunning {
		t.Fatal("Threads search did not reach running state")
	}

	joining := observeThreadsTestJoin(uci)
	commandDone := make(chan struct{})
	go callThreadsTestCommand(commandDone, func() {
		command(io.Discard)
	})
	waitForThreadsTestJoin(t, uci, session, joining, commandDone, releaseHelper, caller)
}

func TestUCIThreadsOptionHasSynchronousPreflightReceipt(t *testing.T) {
	uci := newThreadsTestUCI(t)
	var output bytes.Buffer
	uci.handleSetOption([]string{"name", "Threads", "value", "2"}, &output)
	uci.handleIsReady(&output)
	want := "info string threads configured 2 effective 2\nreadyok\n"
	if output.String() != want || uci.searcher.ThreadCount() != 2 {
		t.Fatalf("Threads preflight output/count=%q/%d, want %q/2", output.String(), uci.searcher.ThreadCount(), want)
	}

	output.Reset()
	uci.handleSetOption([]string{"name", "Threads", "value", "0"}, &output)
	if output.Len() != 0 || uci.searcher.ThreadCount() != 2 {
		t.Fatalf("invalid Threads changed output/count=%q/%d", output.String(), uci.searcher.ThreadCount())
	}
}

func TestUCIAcceptedGoReportsConfiguredAndEffectiveThreads(t *testing.T) {
	for _, test := range []struct {
		name      string
		args      []string
		effective int
	}{
		{"depth", []string{"depth", "1"}, 2},
		{"nodes", []string{"nodes", "64"}, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			uci := newThreadsTestUCI(t)
			if err := uci.searcher.ConfigureThreads(2); err != nil {
				t.Fatal(err)
			}
			var output bytes.Buffer
			session := startThreadsTestSearch(t, uci, test.args, &output)
			if session == nil {
				t.Fatal("go did not publish a session")
			}
			waitUCIChannel(t, session.done, "Threads go completion")
			line := "info string threads configured 2 effective " + string(rune('0'+test.effective))
			if strings.Count(output.String(), line+"\n") != 1 {
				t.Fatalf("effective diagnostic count/output:\n%s", output.String())
			}
			if !strings.Contains(output.String(), "bestmove ") {
				t.Fatalf("Threads go omitted bestmove:\n%s", output.String())
			}
		})
	}
}

func TestUCIDuplicateGoDoesNotEmitSecondThreadsReceipt(t *testing.T) {
	uci := newThreadsTestUCI(t)
	if err := uci.searcher.ConfigureThreads(2); err != nil {
		t.Fatal(err)
	}
	entered, blockSetup, releaseSetup := newUCISetupGate(t)
	uci.copyPosition = func(pos *Position) *Position {
		blockSetup()
		return pos.Copy()
	}
	var output bytes.Buffer
	uci.handleGo([]string{"depth", "4"}, &output)
	waitUCIChannel(t, entered, "Threads duplicate-go setup")
	uci.lifecycleMu.Lock()
	session := uci.activeSearch
	uci.lifecycleMu.Unlock()
	if session == nil {
		t.Fatal("missing active search")
	}
	// The second go stops the first search, which answers, and only then starts.
	joining := observeThreadsTestJoin(uci)
	goDone := make(chan struct{})
	var second bytes.Buffer
	go callThreadsTestCommand(goDone, func() {
		uci.handleGo([]string{"depth", "1"}, &second)
	})
	select {
	case join := <-joining:
		if join.session != session {
			t.Fatal("second go tried to join a different session")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second go did not reach the join")
	}
	waitUCIChannel(t, session.cancelled, "duplicate-go replacement cancellation")
	releaseSetup()
	waitUCIChannel(t, goDone, "duplicate-go replacement")
	uci.handleStop(io.Discard)
	line := "info string threads configured 2 effective 1\n"
	if strings.Count(output.String(), line) != 1 || strings.Count(output.String(), "bestmove ") != 1 {
		t.Fatalf("replaced search emitted unexpected receipts:\n%s", output.String())
	}
	if strings.Count(second.String(), "bestmove ") != 1 {
		t.Fatalf("second go was not answered once:\n%s", second.String())
	}
}

func TestUCIThreadsReconfigurationCancelsAndJoinsPreparedSession(t *testing.T) {
	uci := newThreadsTestUCI(t)
	if err := uci.searcher.ConfigureThreads(2); err != nil {
		t.Fatal(err)
	}
	entered, blockSetup, releaseSetup := newUCISetupGate(t)
	uci.copyPosition = func(pos *Position) *Position {
		blockSetup()
		return pos.Copy()
	}
	var searchOutput bytes.Buffer
	uci.handleGo([]string{"depth", "8"}, &searchOutput)
	waitUCIChannel(t, entered, "Threads reconfigure setup")
	uci.lifecycleMu.Lock()
	session := uci.activeSearch
	uci.lifecycleMu.Unlock()
	if session == nil {
		t.Fatal("missing prepared session")
	}
	var optionOutput bytes.Buffer
	joining := observeThreadsTestJoin(uci)
	done := make(chan struct{})
	go callThreadsTestCommand(done, func() {
		uci.handleSetOption([]string{"name", "Threads", "value", "3"}, &optionOutput)
	})
	waitForThreadsTestJoin(t, uci, session, joining, done, releaseSetup, "Threads reconfiguration")
	if uci.searcher.ThreadCount() != 3 || optionOutput.String() != "info string threads configured 3 effective 3\n" {
		t.Fatalf("reconfigure count/output=%d/%q", uci.searcher.ThreadCount(), optionOutput.String())
	}
	if strings.Count(searchOutput.String(), "bestmove ") != 1 {
		t.Fatalf("replaced search did not answer its go once:\n%s", searchOutput.String())
	}
}

func TestUCIThreadsOneKeepsOrdinaryGoDiagnosticFree(t *testing.T) {
	uci := newThreadsTestUCI(t)
	var output bytes.Buffer
	session := startThreadsTestSearch(t, uci, []string{"depth", "1"}, &output)
	if session == nil {
		t.Fatal("missing session")
	}
	waitUCIChannel(t, session.done, "Threads=1 completion")
	if strings.Contains(output.String(), "info string threads configured") {
		t.Fatalf("default Threads=1 changed ordinary go output:\n%s", output.String())
	}
}

func TestUCIThreadsQuitJoinsActiveHelpers(t *testing.T) {
	uci := newThreadsTestUCI(t)
	if err := uci.searcher.ConfigureThreads(2); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	runThreadsTestCommandWithActiveHelper(t, uci, &output, uci.handleQuit, "quit")
}

func TestUCIThreadsStopEmitsExactlyOneBestMove(t *testing.T) {
	uci := newThreadsTestUCI(t)
	if err := uci.searcher.ConfigureThreads(2); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	runThreadsTestCommandWithActiveHelper(t, uci, &output, uci.handleStop, "stop")
	if got := strings.Count(output.String(), "bestmove "); got != 1 {
		t.Fatalf("explicit stop emitted %d bestmoves:\n%s", got, output.String())
	}
}

func TestUCIThreadsEOFJoinsSession(t *testing.T) {
	uci := newThreadsTestUCI(t)
	entered, blockSetup, releaseSetup := newUCISetupGate(t)
	uci.copyPosition = func(pos *Position) *Position {
		blockSetup()
		return pos.Copy()
	}
	reader, writer := io.Pipe()
	t.Cleanup(func() {
		_ = writer.Close()
		_ = reader.Close()
	})

	var output bytes.Buffer
	joining := observeThreadsTestJoin(uci)
	runDone := make(chan struct{})
	go callThreadsTestCommand(runDone, func() {
		uci.Run(reader, &output)
	})
	if _, err := io.WriteString(writer, "setoption name Threads value 2\nposition fen 6k1/8/8/8/3Q4/8/8/K7 w - - 0 1\ngo infinite\n"); err != nil {
		t.Fatal(err)
	}
	waitUCIChannel(t, entered, "Threads EOF setup")
	uci.lifecycleMu.Lock()
	session := uci.activeSearch
	uci.lifecycleMu.Unlock()
	if session == nil {
		t.Fatal("missing active Threads search at EOF")
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	// EOF must suppress per-go output before setup can resume.
	waitForThreadsTestJoin(t, uci, session, joining, runDone, releaseSetup, "Run on EOF")
	const want = "info string threads configured 2 effective 2\n"
	if got := output.String(); got != want {
		t.Fatalf("EOF output = %q, want %q", got, want)
	}
}

func TestUCIThreadsDiagnosticPanicCompletesWithLegalFallback(t *testing.T) {
	uci := newThreadsTestUCI(t)
	if err := uci.searcher.ConfigureThreads(2); err != nil {
		t.Fatal(err)
	}
	output := &panicFirstSetupWriter{entered: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(output.unblock)
	uci.handleGo([]string{"depth", "2"}, output)
	waitUCIChannel(t, output.entered, "Threads diagnostic panic")
	uci.lifecycleMu.Lock()
	session := uci.activeSearch
	uci.lifecycleMu.Unlock()
	if session == nil || session.fallback == EmptyMove {
		t.Fatal("Threads diagnostic ran before session publication and legal fallback")
	}
	want := session.fallback.ToString()
	output.unblock()
	waitUCIPanicCompletion(t, session)
	got := output.buf.String()
	if !strings.Contains(got, "info string error search session failed: injected pre-search output failure") ||
		strings.Count(got, "bestmove ") != 1 || !strings.Contains(got, "bestmove "+want) {
		t.Fatalf("Threads diagnostic panic lost error/fallback:\n%s", got)
	}
}

func TestUCIThreadsReceiptUsesCancelledSetupWidth(t *testing.T) {
	uci := newThreadsTestUCI(t)
	if err := uci.searcher.ConfigureThreads(3); err != nil {
		t.Fatal(err)
	}
	uci.searcher.smpHooks = &smpSearchHooks{afterRootCopy: func(worker int) {
		if worker == 1 {
			uci.searcher.RequestStop()
		}
	}}
	var output bytes.Buffer
	session := startThreadsTestSearch(t, uci, []string{"depth", "4"}, &output)
	if session == nil {
		t.Fatal("missing cancelled-setup session")
	}
	waitUCIChannel(t, session.done, "cancelled setup Threads receipt")
	if strings.Count(output.String(), "info string threads configured 3 effective 1\n") != 1 ||
		strings.Contains(output.String(), "info string threads configured 3 effective 3") {
		t.Fatalf("cancelled setup reported dishonest width:\n%s", output.String())
	}
}
