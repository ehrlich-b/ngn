package engine

import (
	"fmt"
	"math/rand"
	"os"
	"slices"
	"strings"
	"testing"
	"unsafe"
)

func TestV2NNUEStateUCI(t *testing.T) {
	want := []string{
		"option name V2_ComplexRFP type spin default 0 min -256 max 256",
		"option name V2_ComplexFut type spin default 0 min -256 max 256",
		"option name V2_ComplexLMR type spin default 0 min -1024 max 1024",
		"option name V2_L1DeltaLMR type spin default 0 min -1024 max 1024",
	}
	for _, mode := range []string{"", "0", "true", "1"} {
		t.Setenv("NGN_TUNABLES", mode)
		options := advertisedUCIOptionLines(runUCI(t, "uci\nquit\n"))
		var advertised []string
		for _, option := range options {
			if strings.HasPrefix(option, "option name V2_Complex") ||
				strings.HasPrefix(option, "option name V2_L1Delta") {
				advertised = append(advertised, option)
			}
		}
		if mode == "1" && !slices.Equal(advertised, want) || mode != "1" && len(advertised) != 0 {
			t.Fatalf("NGN_TUNABLES=%q: got %v", mode, advertised)
		}
	}
	t.Log("four exact spin declarations at NGN_TUNABLES=1; hidden at empty, 0, and true")
}

func TestV2NNUEStateCache(t *testing.T) {
	setSearchOptionForTest(t, &v2L1DeltaLMR, 0)
	e, pos := ngp2EvalPostWorker(t, ngp2RookEndgame)
	bucket := e.nnue.network.bucket(pos)
	head := &e.nnue.network.ngp2.heads[bucket]
	*head = ngp2Head{
		l1Bias:     [ngp2L1]int32{0: -1, 1: 65, 14: 10000, 15: 256},
		l1Weight:   make([]int8, ngp2L1*e.nnue.network.hidden),
		skipWeight: 4096,
		outputBias: -4144,
	}
	s, info := new(v2State), &SearchInfo{evaluator: e}
	key := pos.Hash()
	want := ngp2EvalState{positional: -60, l1: [ngp2L1 - 1]byte{1: 1, 14: 127}, kind: ngp2Stack}
	var got ngp2EvalState
	score := s.rawEval(pos, info, key, &got)
	if unsafe.Sizeof(v2EvalEntry{}) != 16 || s.evalL1 != nil || got != (ngp2EvalState{positional: want.positional}) ||
		*e.ngp2EvalState() != got {
		t.Fatalf("disabled L1 cache: frame=%+v evaluator=%+v side entries=%d", got, e.ngp2EvalState(), len(s.evalL1))
	}
	v2L1DeltaLMR = 64
	s.prepareEvalCache()
	if enabledScore := s.rawEval(pos, info, key, &got); enabledScore != score {
		t.Fatalf("enabling L1 changed score: %d != %d", enabledScore, score)
	}
	if got != want || *e.ngp2EvalState() != want {
		t.Fatalf("cache miss: score %d state %+v, want %+v", score, got, want)
	}
	e.nnue.ngp2Eval = ngp2EvalState{}
	if hitScore := s.rawEval(pos, info, key, &got); hitScore != score || got != want {
		t.Fatalf("cache hit: score %d state %+v, want %d %+v", hitScore, got, score, want)
	}

	head.affine = make([]int16, e.nnue.network.hidden)
	e.SearchSTM(pos)
	if got := *e.ngp2EvalState(); got != (ngp2EvalState{positional: -64, kind: ngp2Affine}) {
		t.Fatalf("affine state: %+v", got)
	}

	legacy, err := LoadNGNN1("../testdata/ngnn1/random_h32.nnue")
	if err != nil {
		t.Fatal(err)
	}
	info.evaluator = ngnn1NewWorker(t, legacy, pos)
	s.clear()
	s.rawEval(pos, info, key, &got)
	if got != (ngp2EvalState{}) {
		t.Fatalf("legacy state: %+v", got)
	}
	t.Log("cache hit and miss preserve NGP2 state; affine L1 and legacy metadata are absent")
}

func TestV2NNUEStateL1Delta(t *testing.T) {
	s := new(v2State)
	s.fr(0).ngp2Eval = ngp2EvalState{kind: ngp2Stack, l1: [ngp2L1 - 1]byte{0: 127, 4: 9, 14: 5}}
	s.fr(1).ngp2Eval = ngp2EvalState{kind: ngp2Stack, l1: [ngp2L1 - 1]byte{0: 3, 4: 17, 14: 127}}
	s.fr(2).ngp2Eval = ngp2EvalState{kind: ngp2Stack, l1: [ngp2L1 - 1]byte{0: 3, 4: 17, 14: 127}}
	for ply, want := range []int{0, 0, 254} {
		if got := s.l1Delta(ply); got != want {
			t.Fatalf("ply %d: delta %d, want %d", ply, got, want)
		}
	}
	for _, ply := range []int{0, 2} {
		frame := &s.fr(ply).ngp2Eval
		frame.kind = 0
		if got := s.l1Delta(2); got != 0 {
			t.Fatalf("missing frame %d: delta %d, want 0", ply, got)
		}
		frame.kind = ngp2Stack
	}
	t.Log("two-ply delta 254 with an identical one-ply frame, zero with either frame missing or ply < 2")
}

// Seed the raw-eval cache at the node under test. Search loads the metadata into
// its frame as usual, while the static oracle makes descendant scores predictable.
func v2NNUEAdjustmentNode(t *testing.T, depth, eval int) (*Position, *SearchInfo, *v2State) {
	t.Helper()
	pos, info := newProbcutContractStateForFEN(t, pvStartFEN, depth)
	s := info.history.v2state()
	s.prepare(info)
	state := ngp2EvalState{
		kind: ngp2Stack, positional: -803,
		l1: [ngp2L1 - 1]byte{127, 127, 127, 127, 127, 127, 65},
	}
	key := s.key(pos.Hash(), pos.HalfMoveClock)
	index := key & (1<<v2EvalCacheBits - 1)
	s.evalCache[index] = v2EvalEntry{key: key, eval: int32(eval), positional: state.positional}
	if s.evalL1 != nil {
		s.evalL1[index] = v2EvalL1{l1: state.l1, kind: state.kind}
	}
	s.fr(0).ngp2Eval.kind = ngp2Stack
	// The intervening ply has the same L1 as the node under test.
	s.fr(1).ngp2Eval = state
	return pos, info, s
}

func TestV2NNUEStateAdjustments(t *testing.T) {
	const ply = 2
	t.Run("ComplexRFP", func(t *testing.T) {
		const depth, eval = 3, 410
		setSearchOptionForTest(t, &v2RFPMul, 100)
		// At this node improving is true, the opponent-worsening flag is
		// false, and correction is zero. The starting margin is 3*100-50.
		const baseMargin = 250
		for _, tc := range []struct{ spin, delta int }{{0, 0}, {64, 200}, {-64, -200}} {
			setSearchOptionForTest(t, &v2ComplexRFP, tc.spin)
			boundary := eval - (baseMargin + tc.delta)
			for _, beta := range []int{boundary, boundary + 1} {
				pos, info, s := v2NNUEAdjustmentNode(t, depth, eval)
				enteredLoop := false
				s.moveLoopObserver = func(p int) {
					if p == ply {
						enteredLoop = true
					}
				}
				score := s.search(pos, info, depth, ply, beta-1, beta, false)
				wantCut := beta == boundary
				if enteredLoop == wantCut || (wantCut && score != (eval+beta)/2) {
					t.Fatalf("spin=%d beta=%d: move loop=%t score=%d, want RFP cutoff=%t", tc.spin, beta, enteredLoop, score, wantCut)
				}
			}
			t.Logf("spin=%d: margin delta %+d cp at cutoff beta %d", tc.spin, tc.delta, boundary)
		}
	})
	t.Run("ComplexFut", func(t *testing.T) {
		const depth, eval, baseMargin = 1, 0, 250
		setSearchOptionForTest(t, &v2FutBase, baseMargin)
		// Every legal move in the starting position is a non-checking quiet.
		// Depth one and empty history leave only the base and NNUE terms.
		for _, tc := range []struct{ spin, delta int }{{0, 0}, {64, 200}, {-64, -200}} {
			setSearchOptionForTest(t, &v2ComplexFut, tc.spin)
			boundary := eval + baseMargin + tc.delta
			for _, alpha := range []int{boundary - 1, boundary} {
				pos, info, s := v2NNUEAdjustmentNode(t, depth, eval)
				firstPlyMoves := 0
				info.evaluator.transitionObserver = func(_ *Position, e *workerEvaluator) {
					if e.evaluationDepth() == 1 {
						firstPlyMoves++
					}
				}
				s.search(pos, info, depth, ply, alpha, alpha+1, false)
				wantPrune := alpha == boundary
				if firstPlyMoves == 0 || (firstPlyMoves == 1) != wantPrune {
					t.Fatalf("spin=%d alpha=%d: searched %d moves, want futility after first move=%t", tc.spin, alpha, firstPlyMoves, wantPrune)
				}
			}
			t.Logf("spin=%d: margin delta %+d cp at cutoff alpha %d", tc.spin, tc.delta, boundary)
		}
	})
	for _, tc := range []struct {
		name string
		spin *int
		want int
	}{
		{"ComplexLMR", &v2ComplexLMR, -803},
		{"L1DeltaLMR", &v2L1DeltaLMR, -827},
	} {
		t.Run(tc.name, func(t *testing.T) {
			firstReduction := func(value int) int {
				t.Helper()
				setSearchOptionForTest(t, tc.spin, value)
				const depth = 3
				pos, info, s := v2NNUEAdjustmentNode(t, depth, 0)
				found, reduction := false, 0
				s.lmrProbeObserver = func(p, _, _, _, r int) {
					if p == ply && !found {
						found, reduction = true, r
					}
				}
				s.search(pos, info, depth, ply, -1000, 1000, false)
				if !found {
					t.Fatal("crafted node did not reach an LMR probe")
				}
				return reduction
			}
			base := firstReduction(0)
			for _, check := range []struct{ spin, wantDelta int }{
				{0, 0}, {256, tc.want}, {1024, -2048}, {-1024, 2048},
			} {
				if got := firstReduction(check.spin) - base; got != check.wantDelta {
					t.Fatalf("spin=%d: reduction delta %d, want %d", check.spin, got, check.wantDelta)
				}
				t.Logf("spin=%d: reduction delta %+d (1/1024 plies)", check.spin, check.wantDelta)
			}
		})
	}
}

func TestV2NNUEStateCanary(t *testing.T) {
	setSearchOptionForTest(t, &v2L1DeltaLMR, 64)
	path := os.Getenv("NGP2_STATE_CANARY")
	if path == "" {
		t.Skip("set NGP2_STATE_CANARY to a stack-head NGP2 net")
	}
	if !ngp2AVX2Build || !ngnn7HasAVX2 {
		t.Fatal("the canary parity test requires AVX2 dispatch")
	}
	net, err := LoadNGNN1(path)
	if err != nil {
		t.Fatal(err)
	}
	if net.ngp2 == nil || net.ngp2.heads[0].affine != nil {
		t.Fatal("expected a stack-head NGP2 net")
	}
	seeds := ngp2Seeds(t)
	random := rand.New(rand.NewSource(92005))
	var e *workerEvaluator
	for i := 0; i < 20; i++ {
		t.Run(fmt.Sprintf("position-%02d", i+1), func(t *testing.T) {
			pos, err := ParseFEN(seeds[i%len(seeds)])
			if err != nil {
				t.Fatal(err)
			}
			for step := 0; step < i/len(seeds); step++ {
				if legal := GenerateLegalMoves(pos); len(legal) != 0 {
					pos.MakeMove(ngp2RandomMove(random, legal))
				}
			}
			if e == nil {
				e = ngnn1NewWorker(t, net, pos)
			} else if err := e.Reset(pos); err != nil {
				t.Fatal(err)
			}
			acc := e.nnue.at(0)
			us, them := acc[:net.hidden], acc[net.hidden:]
			if pos.Turn() == Black {
				us, them = them, us
			}
			head := &net.ngp2.heads[net.bucket(pos)]
			want := ngp2EvalState{kind: ngp2Stack}
			raw := ngp2PositionalGo(head, us, them, &want.l1)
			want.positional = int32(raw / pairedScoreDivisor)
			if os.Getenv("NGP2_STATE_FLIP_SCALAR") == "1" {
				want.l1[7] ^= 1
			}
			e.searchStaticEval(pos)
			if got := *e.ngp2EvalState(); got != want {
				t.Fatalf("scalar state %+v != AVX2 state %+v; FEN %s", want, got, GenerateFEN(pos))
			}
			if i == 0 {
				if allocs := testing.AllocsPerRun(50, func() { e.searchStaticEval(pos) }); allocs != 0 {
					t.Fatalf("AVX2 evaluation: %v allocations per call", allocs)
				}
				if allocs := testing.AllocsPerRun(50, func() { ngp2PositionalGo(head, us, them, &want.l1) }); allocs != 0 {
					t.Fatalf("scalar head: %v allocations per call", allocs)
				}
			}
		})
	}
	t.Log("20 varied positions: positional cp and 15 L1 bytes bit-exact; zero allocations")
}
