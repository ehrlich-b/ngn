package engine

import (
	"bytes"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const ngp2RookEndgame = "4k3/8/8/8/8/8/4R3/5K2 b - - 0 1"

func TestNGP2EvalPostDefaults(t *testing.T) {
	if ngp2PsqtPct != 85 || ngp2PosPct != 110 {
		t.Fatalf("NGP2 blend defaults: PSQT=%d positional=%d, want 85 and 110", ngp2PsqtPct, ngp2PosPct)
	}
}

func TestNGP2EvalPostUCI(t *testing.T) {
	want := []string{
		"option name NGP2_PsqtPct type spin default 85 min 0 max 200",
		"option name NGP2_PosPct type spin default 110 min 0 max 200",
		"option name NGP2_MatBase type spin default 0 min 0 max 20000",
		"option name NGP2_MatRef type spin default 7800 min 1 max 20000",
		"option name NGP2_Rule50 type spin default 0 min 0 max 1000",
	}
	for _, mode := range []string{"", "0", "true", "1"} {
		t.Setenv("NGN_TUNABLES", mode)
		var got []string
		for _, line := range advertisedUCIOptionLines(runUCI(t, "uci\nquit\n")) {
			if strings.HasPrefix(line, "option name NGP2_") {
				got = append(got, line)
			}
		}
		if mode == "1" && !slices.Equal(got, want) || mode != "1" && len(got) != 0 {
			t.Fatalf("NGN_TUNABLES=%q: got %v", mode, got)
		}
	}
	t.Logf("five exact spin advertisements with NGN_TUNABLES=1; absent with empty, 0 or true")
}

func ngp2EvalPostWorker(t *testing.T, fen string) (*workerEvaluator, *Position) {
	t.Helper()
	setSearchOptionForTest(t, &NNUERule50, 0)
	setSearchOptionForTest(t, &W2MaterialScale, 0)
	net, err := ReadNGNN1(bytes.NewReader(ngp2TestFile()))
	if err != nil {
		t.Fatal(err)
	}
	pos, err := ParseFEN(fen)
	if err != nil {
		t.Fatal(err)
	}
	return ngnn1NewWorker(t, net, pos), pos
}

func TestNGP2EvalPostBlend(t *testing.T) {
	e, pos := ngp2EvalPostWorker(t, ngp2RookEndgame)
	n := e.nnue.network
	bucket := n.bucket(pos)
	acc := e.nnue.at(0)
	us, them := acc[n.hidden:], acc[:n.hidden]
	psqt := &e.nnue.psqtStack[e.nnue.frames[0].slot]
	// Use a signed, odd difference large enough for either percentage to
	// change the score after integer conversion to centipawns.
	psqt[0][bucket], psqt[1][bucket] = 1337, -714
	diff := int64(psqt[1][bucket]) - int64(psqt[0][bucket])
	for _, head := range []struct {
		name       string
		weights    ngp2Head
		positional int64
	}{
		{"affine", ngp2Head{outputBias: 4111, affine: make([]int16, n.hidden)}, 4111},
		{"stack", ngp2Head{outputBias: -4111, l1Bias: [ngp2L1]int32{15: 142}, l1Weight: make([]int8, ngp2L1*n.hidden), skipWeight: 4096}, -3969},
	} {
		t.Run(head.name, func(t *testing.T) {
			n.ngp2.heads[bucket] = head.weights
			if got := ngp2PositionalGo(&head.weights, us, them, nil); got != head.positional {
				t.Fatalf("scalar positional=%d, want %d", got, head.positional)
			}
			raw := int((head.positional + diff/2) / 64)
			defaultBlend := int((head.positional*110/100 + (diff/2)*85/100) / 64)
			if got := e.searchStaticEval(pos); got != defaultBlend {
				t.Fatalf("default=%d, want %d", got, defaultBlend)
			}
			setSearchOptionForTest(t, &ngp2PsqtPct, 50)
			setSearchOptionForTest(t, &ngp2PosPct, 150)
			want := int((head.positional*150/100 + (diff/2)*50/100) / 64)
			if got := e.searchStaticEval(pos); got != want || want == raw {
				t.Fatalf("blend=%d, want %d, raw=%d", got, want, raw)
			}
			if got := e.nnue.evaluatePosition(0, pos, n); got != raw {
				t.Fatalf("raw diagnostic=%d, want %d", got, raw)
			}
			t.Logf("raw=%d blend=%d dispatch AVX2=%t", raw, want, ngp2FixtureHasAVX2())
		})
	}
}

func TestNGP2EvalPostMaterial(t *testing.T) {
	setSearchOptionForTest(t, &ngp2PsqtPct, 100)
	setSearchOptionForTest(t, &ngp2PosPct, 100)
	for _, tc := range []struct {
		name, fen string
		material  int64
	}{
		{"start", "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1", 8060},
		{"rook", ngp2RookEndgame, 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, pos := ngp2EvalPostWorker(t, tc.fen)
			raw := e.nnue.evaluatePosition(0, pos, e.nnue.network)
			if got := e.searchStaticEval(pos); got != raw || raw == 0 {
				t.Fatalf("unscaled=%d, want nonzero raw score %d", got, raw)
			}
			setSearchOptionForTest(t, &ngp2MatRef, 8060)
			if got := e.searchStaticEval(pos); got != raw {
				t.Fatalf("material reference alone changed raw=%d to %d", raw, got)
			}
			setSearchOptionForTest(t, &ngp2MatBase, 1000)
			want := int(int64(raw) * (1000 + tc.material) / (1000 + 8060))
			if got := e.searchStaticEval(pos); got != want ||
				tc.name == "start" && got != raw || tc.name == "rook" && abs(got) >= abs(raw) {
				t.Fatalf("material score=%d, want %d from %d", got, want, raw)
			}
			t.Logf("material=%d raw=%d scaled=%d dispatch AVX2=%t", tc.material, raw, want, ngp2FixtureHasAVX2())
		})
	}
}

func TestNGP2EvalPostRule50(t *testing.T) {
	setSearchOptionForTest(t, &ngp2PsqtPct, 100)
	setSearchOptionForTest(t, &ngp2PosPct, 100)
	e, pos := ngp2EvalPostWorker(t, ngp2RookEndgame)
	head := &e.nnue.network.ngp2.heads[e.nnue.network.bucket(pos)]
	for _, bias := range []int32{8201, -8201} {
		head.outputBias = bias
		t.Run("bias_"+strconv.FormatInt(int64(bias), 10), func(t *testing.T) {
			raw := e.nnue.evaluatePosition(0, pos, e.nnue.network)
			if raw == 0 || (raw > 0) != (bias > 0) {
				t.Fatalf("fixture did not produce an evaluation with sign of %d: %d", bias, raw)
			}
			for _, clock := range []uint8{0, 100, 200, 255} {
				pos.HalfMoveClock = clock
				if got := e.searchStaticEval(pos); got != raw {
					t.Fatalf("undamped at clock %d = %d, want raw=%d", clock, got, raw)
				}
			}
			setSearchOptionForTest(t, &NNUERule50, 1)
			pos.HalfMoveClock = 100
			if got, want := e.searchStaticEval(pos), raw*156/256; got != want {
				t.Fatalf("legacy NNUE damping=%d, want %d", got, want)
			}
			setSearchOptionForTest(t, &ngp2Rule50, 200)
			for _, clock := range []uint8{0, 100, 200, 255} {
				pos.HalfMoveClock = clock
				want := int(int64(raw) * max(0, 200-int64(clock)) / 200)
				if got := e.searchStaticEval(pos); got != want {
					t.Fatalf("clock %d: damped=%d, want %d, raw=%d", clock, got, want, raw)
				}
				t.Logf("clock=%d raw=%d damped=%d dispatch AVX2=%t", clock, raw, want, ngp2FixtureHasAVX2())
			}
			setSearchOptionForTest(t, &NNUERule50, 0)
			info := SearchInfo{evaluator: e}
			if hash := pos.Hash(); info.ttKey(hash, 1) == info.ttKey(hash, 2) {
				t.Fatal("clock-damped searches must separate TT bounds across clocks")
			}
		})
	}
}

func TestNGP2EvalPostLimits(t *testing.T) {
	e, pos := ngp2EvalPostWorker(t, ngp2RookEndgame)
	n := e.nnue.network
	bucket := n.bucket(pos)
	head := &n.ngp2.heads[bucket]
	clear(head.affine)
	psqt := &e.nnue.psqtStack[e.nnue.frames[0].slot]
	*psqt = [2][ngp2Buckets]int32{}
	setSearchOptionForTest(t, &ngp2PsqtPct, 200)
	setSearchOptionForTest(t, &ngp2PosPct, 200)
	setSearchOptionForTest(t, &ngp2MatBase, 20000)
	setSearchOptionForTest(t, &ngp2MatRef, 20000)
	setSearchOptionForTest(t, &ngp2Rule50, 1000)
	pos.HalfMoveClock = 100
	for _, bias := range []int32{math.MaxInt32, math.MinInt32} {
		head.outputBias = bias
		weighted := int64(bias) * 200 / 100
		narrow := bias * int32(200) / 100
		if int64(narrow) == weighted {
			t.Fatal("overflow control needs an int32 wrap")
		}
		netScore := max(-24999, min(24999, weighted/64))
		want := int((netScore * 20500 / 40000) * 900 / 1000)
		if got := e.searchStaticEval(pos); got != want {
			t.Fatalf("limits: got %d, want %d", got, want)
		}
		t.Logf("head=%d int64 weighted=%d int32 weighted=%d final=%d", bias, weighted, narrow, want)
	}
	setSearchOptionForTest(t, &ngp2MatRef, 1)
	pos.HalfMoveClock = 0
	for _, bias := range []int32{math.MaxInt32, math.MinInt32} {
		head.outputBias = bias
		want := 24999
		if bias < 0 {
			want = -want
		}
		if got := e.searchStaticEval(pos); got != want {
			t.Fatalf("amplified score=%d, want clamp %d", got, want)
		}
	}
}
