//go:build amd64 && amd64.v3 && !purego && !race

package engine

import (
	"math/rand"
	"testing"
)

func TestNGNN7CompactL1AVX512(t *testing.T) {
	need512(t, ngnn7UseAVX512VNNI, "AVX512_VNNI, or it is switched off")

	rng := rand.New(rand.NewSource(7))
	for _, h := range []int{32, 64, 768, ngnn1MaxHidden} {
		us, them := make([]int16, h), make([]int16, h)
		inputs := make([]byte, 2*h)
		head := ngnn7Head{l1: make([]int8, 2*h*ngnn7L1)}
		for trial := 0; trial < 32; trial++ {
			for i := range us {
				us[i] = int16(rng.Intn(512) - 128)
				them[i] = int16(rng.Intn(512) - 128)
			}
			us[0], them[h-1] = -32768, 32767
			for i := range head.l1 {
				head.l1[i] = int8(rng.Intn(256) - 128)
			}
			for i := range head.l1Bias {
				head.l1Bias[i] = int32(rng.Intn(1<<16) - (1 << 15))
			}
			head.l1Bias[0], head.l1Bias[7] = -ngnn7BiasLimit, ngnn7BiasLimit

			ngnn7ActivateGo(inputs[:h], us)
			ngnn7ActivateGo(inputs[h:], them)
			var sums [ngnn7L1]int32
			ngnn7L1AVX2(&inputs[0], &head.l1[0], len(inputs), &sums)
			var want, got [ngnn7L1]byte
			for i, sum := range sums {
				want[i] = ngnn7Clip(sum + head.l1Bias[i])
			}
			ngnn7CompactL1AVX512(&us[0], &them[0], h, &head.l1[0], &head.l1Bias, &got)
			if got != want {
				t.Fatalf("H%d trial %d: activations %v, want %v", h, trial, got, want)
			}
		}
	}
}
