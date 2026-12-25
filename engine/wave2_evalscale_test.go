package engine

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestMaterialScaleUCI(t *testing.T) {
	t.Setenv("NGN_TUNABLES", "1")
	if W2MaterialScale != 0 || W2MaterialBase != 8060 || W2MaterialDivisor != 16120 {
		t.Fatal("unexpected material scale defaults")
	}
	originalSearchOptions(t)
	u := NewUCIEngine()
	var out bytes.Buffer
	u.handleUCI(&out)
	for _, option := range []struct {
		name          string
		value         *int
		def, min, max int
	}{
		{"W2MaterialScale", &W2MaterialScale, 0, 0, 1},
		{"W2MaterialBase", &W2MaterialBase, 8060, 0, 32240},
		{"W2MaterialDivisor", &W2MaterialDivisor, 16120, 1, 40300},
	} {
		t.Run(option.name, func(t *testing.T) {
			advert := fmt.Sprintf("option name %s type spin default %d min %d max %d\n", option.name, option.def, option.min, option.max)
			if !strings.Contains(out.String(), advert) {
				t.Fatalf("missing %q", advert)
			}
			history := &u.searcher.configuredWorkers()[0].history
			for _, tc := range []struct {
				input string
				want  int
			}{
				{fmt.Sprint(option.max + 1), option.max},
				{"invalid", option.max},
				{fmt.Sprint(option.min - 1), option.min},
				{fmt.Sprint(option.def), option.def},
			} {
				changed := *option.value != tc.want
				history.pawnCorrectionHistory[White][0] = 100
				u.searcher.TTStore(12345, EmptyMove, 42, 4, Exact, false)
				u.handleSetOption([]string{"name", strings.ToLower(option.name), "value", tc.input}, io.Discard)
				if *option.value != tc.want {
					t.Fatalf("input %s set %d, want %d", tc.input, *option.value, tc.want)
				}
				_, _, _, _, hit, _ := u.searcher.TTProbe(12345)
				cleared := history.pawnCorrectionHistory[White][0] == 0
				if hit == changed || cleared != changed {
					t.Fatalf("input %s changed=%t, TT hit=%t, history cleared=%t", tc.input, changed, hit, cleared)
				}
			}
		})
	}
}

func TestMaterialScaleArithmetic(t *testing.T) {
	originalSearchOptions(t)
	start := newUCIStartingPosition()
	bare, err := ParseFEN("4k3/8/8/8/8/8/8/4K3 w - - 0 1")
	if err != nil {
		t.Fatal(err)
	}
	W2MaterialBase, W2MaterialDivisor = 0, 1
	if got := scaleNNUESearchScore(10000, bare); got != 10000 {
		t.Fatalf("disabled scale changed score to %d", got)
	}
	W2MaterialScale = 1
	for _, tc := range []struct{ base, divisor, floor int }{
		{24180, 32240, 7500}, {13433, 21493, 6249}, {8060, 16120, 5000},
		{2687, 10747, 2500}, {0, 8060, 0},
	} {
		W2MaterialBase, W2MaterialDivisor = tc.base, tc.divisor
		if got := scaleNNUESearchScore(10000, start); got != 10000 {
			t.Fatalf("base %d divisor %d changed starting score to %d", tc.base, tc.divisor, got)
		}
		if got := scaleNNUESearchScore(-10000, bare); got != -tc.floor {
			t.Fatalf("base %d divisor %d gave %d, want %d", tc.base, tc.divisor, got, -tc.floor)
		}
	}
	W2MaterialBase, W2MaterialDivisor = 32240, 1
	for _, sign := range []int{-1, 1} {
		if got := scaleNNUESearchScore(sign*10000, start); got != sign*(MATE_IN_MAX-1) {
			t.Fatalf("static score entered mate range: %d", got)
		}
		if got := scaleNNUESearchScore(sign*MATE_VALUE, start); got != sign*MATE_VALUE {
			t.Fatalf("changed mate score to %d", got)
		}
	}
}

func TestMaterialScaleWorker(t *testing.T) {
	originalSearchOptions(t)
	p, err := ParseFEN("4k3/8/8/8/8/8/4P3/4K3 w - - 0 1")
	if err != nil {
		t.Fatal(err)
	}
	net := ngnn3TestNetwork(t, 32, false)
	nnue := ngnn1NewWorker(t, net, p)
	hce := testHCEWorkerEvaluator(nil)
	raw, hceScore := nnue.SearchSTM(p), hce.SearchSTM(p)
	want := raw * 8160 / 16120
	if want == raw {
		t.Fatalf("fixture needs a nonzero scale adjustment, raw score %d", raw)
	}
	W2MaterialScale = 1
	for _, read := range []func(*Position) int{nnue.SearchSTM, nnue.LegacyUndampedSTM} {
		if got := read(p); got != want {
			t.Fatalf("NNUE search score %d, want %d from raw score %d", got, want, raw)
		}
	}
	if got := nnue.nnue.evaluatePosition(0, p, net); got != raw {
		t.Fatalf("cached NNUE score %d, want %d", got, raw)
	}
	if got := hce.SearchSTM(p); got != hceScore {
		t.Fatalf("HCE search score %d, want %d", got, hceScore)
	}
}
