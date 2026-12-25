package engine

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func publicUCIOptionLines() []string {
	options := []string{
		"option name Hash type spin default 128 min 1 max 1024",
		"option name Threads type spin default 1 min 1 max 64",
		"option name MultiPV type spin default 1 min 1 max 64",
		"option name SyzygyPath type string default <empty>",
		"option name SyzygyProbeDepth type spin default 1 min 1 max 100",
		"option name Syzygy50MoveRule type check default true",
		"option name SyzygyProbeLimit type spin default 7 min 0 max 7",
		"option name Move Overhead type spin default 100 min 0 max 5000",
		fmt.Sprintf("option name W2ScoreTime type spin default %d min 0 max 1", acceptedOptionDefaults["W2ScoreTime"]),
		"option name OwnBook type check default false",
		"option name EvalFile type string default <empty>",
	}
	if !reportEmbeddedNetSHA256 {
		options = append(options, "option name EvalSpec type string default <empty>")
	}
	if sf17Available {
		options = append(options,
			"option name EvalScalePct type string default "+sf17DefaultScalePct,
			"option name EvalPost type combo default raw var raw var sf17",
		)
	}
	return append(options, "option name UseNNUE type check default false", "option name PP3WideThreats type check default false")
}

func advertisedUCIOptionLines(output string) []string {
	var options []string
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "option name ") {
			options = append(options, line)
		}
	}
	return options
}

func TestUCIAdvertisesOnlyPublicOptionsByDefault(t *testing.T) {
	for _, mode := range []string{"", "0", "true"} {
		t.Run(fmt.Sprintf("NGN_TUNABLES=%q", mode), func(t *testing.T) {
			t.Setenv("NGN_TUNABLES", mode)
			got := advertisedUCIOptionLines(runUCI(t, "uci\nquit\n"))
			want := publicUCIOptionLines()
			if !slices.Equal(got, want) {
				t.Fatalf("advertised %d options, want exactly these %d: %v", len(got), len(want), want)
			}
			t.Logf("public options: %v", got)
		})
	}
}

func TestUCIAdvertisesAllTunablesWithOptIn(t *testing.T) {
	t.Setenv("NGN_TUNABLES", "1")
	optedIn := NewUCIEngine()
	t.Setenv("NGN_TUNABLES", "0") // Existing engines retain their startup mode.
	defaultMode := NewUCIEngine()
	t.Setenv("NGN_TUNABLES", "1")
	var output bytes.Buffer
	optedIn.Run(strings.NewReader("uci\nquit\n"), &output)
	got := advertisedUCIOptionLines(output.String())
	want := publicUCIOptionLines()
	for _, p := range TunableSearchParams {
		want = append(want, fmt.Sprintf("option name %s type spin default %d min %d max %d", p.Name, p.Def, p.Min, p.Max))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("advertised %d options, want %d with the registry's exact names, defaults and ranges", len(got), len(want))
	}
	output.Reset()
	defaultMode.Run(strings.NewReader("uci\nquit\n"), &output)
	if got := advertisedUCIOptionLines(output.String()); !slices.Equal(got, publicUCIOptionLines()) {
		t.Fatalf("engine created without opt-in advertised %d options after the environment changed", len(got))
	}
	t.Logf("opt-in options: %d public and %d tunable", len(publicUCIOptionLines()), len(TunableSearchParams))
}

func TestUCIHiddenTunableChangesNodes(t *testing.T) {
	t.Setenv("NGN_TUNABLES", "")
	setSearchOptionForTest(t, &SearchV2, 1)
	setSearchOptionForTest(t, &v2FutBase, v2FutBase)
	uci := NewUCIEngine()
	t.Cleanup(func() { uci.joinSearch(true) })
	var advertisement bytes.Buffer
	uci.handleCommand("uci", &advertisement)
	for _, line := range advertisedUCIOptionLines(advertisement.String()) {
		if strings.HasPrefix(line, "option name V2_FutBase ") {
			t.Fatal("V2_FutBase was advertised without opt-in")
		}
	}
	setDefault := fmt.Sprintf("setoption name V2_FutBase value %d", v2FutBase)

	baseline := uciDepth10Nodes(t, uci)
	uci.handleCommand("setoption name V2_FutBase value 400", io.Discard)
	changed := uciDepth10Nodes(t, uci)
	uci.handleCommand(setDefault, io.Discard)
	restored := uciDepth10Nodes(t, uci)
	uci.handleCommand("setoption name V2_FutBas value 400", io.Discard)
	misspelled := uciDepth10Nodes(t, uci)
	t.Logf("depth 10 nodes: baseline=%d changed=%d restored=%d misspelled=%d", baseline, changed, restored, misspelled)
	if changed == baseline || restored != baseline || misspelled != baseline {
		t.Fatal("only the valid non-default setting should change the node count")
	}
}

func uciDepth10Nodes(t *testing.T, uci *UCIEngine) int {
	t.Helper()
	// Keep the UCI settings but start every probe with cold search state.
	searcher, err := NewSearchEngineWithHash(16)
	if err != nil {
		t.Fatal(err)
	}
	uci.searcher = searcher
	uci.handleCommand("ucinewgame", io.Discard)
	uci.handleCommand("position startpos", io.Discard)
	var output bytes.Buffer
	uci.handleCommand("go depth 10", &output)
	uci.lifecycleMu.Lock()
	session := uci.activeSearch
	uci.lifecycleMu.Unlock()
	if session != nil {
		waitUCIChannel(t, session.done, "depth 10 search completion")
	}
	if !strings.Contains(output.String(), "\nbestmove ") || strings.Contains(output.String(), "info string error") {
		t.Fatalf("search did not complete normally:\n%s", &output)
	}
	for _, line := range strings.Split(output.String(), "\n") {
		if strings.HasPrefix(line, "info depth 10 ") {
			_, fields, _ := strings.Cut(line, " nodes ")
			count, _, _ := strings.Cut(fields, " ")
			if nodes, err := strconv.Atoi(count); err == nil && nodes > 0 {
				return nodes
			}
		}
	}
	t.Fatalf("search did not report depth 10 nodes:\n%s", &output)
	return 0
}
