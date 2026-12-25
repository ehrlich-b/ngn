package engine

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A release that embeds an NGP2 v4 network starts and advertises PP3WideThreats=true.
// GUIs that echo the defaults keep the network, UseNNUE=false still reaches the HCE,
// and the start evaluates like EvalFile=<same file> after PP3WideThreats=true.
func TestEmbeddedV4Defaults(t *testing.T) {
	data := t50416TestFile()
	network, err := ReadNGNN1(bytes.NewReader(data))
	if err != nil || network.fileThreats() == nil {
		t.Fatal("fixture", err)
	}
	var positions []*Position
	for _, fen := range []string{signedBoard + " w - - 0 1", "rnbqkbnr/pppppppp/8/8/4P3/8/PPPP1PPP/RNBQKBNR b KQkq - 0 1", "r3k2r/ppq2ppp/2n1bn2/3pp3/3PP3/2N1BN2/PPQ2PPP/R3K2R w KQkq - 0 9"} {
		pos, err := ParseFEN(fen)
		if err != nil {
			t.Fatal(err)
		}
		positions = append(positions, pos)
	}
	scores := func(u *UCIEngine, want *pp3wideThreatWeights) ([]int, string) {
		t.Helper()
		var got []int
		var backend string
		for _, pos := range positions {
			score, b, err := u.searcher.EvaluateSelected(pos)
			if err != nil {
				t.Fatal(err)
			}
			got, backend = append(got, score), b
		}
		if backend != uciEvaluatorHCE && u.searcher.worker.evaluator.model.identity.pp3wideThreats != want {
			t.Fatal("threat table identity")
		}
		return got, backend
	}
	run := func(u *UCIEngine, command string) string {
		var out bytes.Buffer
		u.handleCommand(command, &out)
		return out.String()
	}

	u := NewUCIEngine()
	if err := u.configureEmbeddedNNUE(network); err != nil {
		t.Fatal(err)
	}
	if out := run(u, "uci"); !strings.Contains(out, "option name PP3WideThreats type check default true\n") {
		t.Fatal("advertised default", out)
	}
	start, backend := scores(u, network.fileThreats())
	if backend == uciEvaluatorHCE {
		t.Fatal("embedded start selected the HCE")
	}
	for _, option := range []string{"PP3WideThreats value true", "EvalFile value <embedded>", "EvalFile value <empty>", "UseNNUE value true"} {
		if out := run(u, "setoption name "+option); strings.Contains(out, "error") {
			t.Fatal(option, out)
		}
		if got, b := scores(u, network.fileThreats()); b != backend || !slices.Equal(got, start) {
			t.Fatal(option, got, b)
		}
	}
	if out := run(u, "setoption name UseNNUE value false"); strings.Contains(out, "error") {
		t.Fatal("UseNNUE=false", out)
	}
	if _, b := scores(u, nil); b != uciEvaluatorHCE {
		t.Fatal("UseNNUE=false kept", b)
	}
	run(u, "setoption name UseNNUE value true")
	if got, b := scores(u, network.fileThreats()); b != backend || !slices.Equal(got, start) {
		t.Fatal("UseNNUE=true again", got, b)
	}
	if out := run(u, "setoption name PP3WideThreats value false"); !strings.Contains(out, "PP3WideThreats=true") || !u.evaluatorConfigSnapshot().usePP3WideThreats {
		t.Fatal("PP3WideThreats=false accepted under the embedded v4 net", out)
	}
	if got, b := scores(u, network.fileThreats()); b != backend || !slices.Equal(got, start) {
		t.Fatal("refused option changed the evaluator", got, b)
	}

	path := filepath.Join(t.TempDir(), "net.nnue")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	f := NewUCIEngine()
	for _, option := range []string{"PP3WideThreats value true", "EvalFile value " + path, "UseNNUE value true"} {
		if out := run(f, "setoption name "+option); strings.Contains(out, "error") {
			t.Fatal(option, out)
		}
	}
	if got, b := scores(f, f.evaluatorConfigSnapshot().network.fileThreats()); b != backend || !slices.Equal(got, start) {
		t.Fatal("EvalFile differs from the embedded start", got, start, b, backend)
	}

	// A network without a file table keeps the old default.
	off := 96 + 13777*2*64
	data = append(data[:off:off], data[off+pp3wideThreatFeatures*64:]...)
	data[4] = 3
	ngp2TestSeal(data)
	plain, err := ReadNGNN1(bytes.NewReader(data))
	if err != nil || plain.fileThreats() != nil {
		t.Fatal("v3 fixture", err)
	}
	p := NewUCIEngine()
	if err := p.configureEmbeddedNNUE(plain); err != nil {
		t.Fatal(err)
	}
	if out := run(p, "uci"); !strings.Contains(out, "option name PP3WideThreats type check default false\n") || p.evaluatorConfigSnapshot().usePP3WideThreats {
		t.Fatal("v3 default", out)
	}
}
