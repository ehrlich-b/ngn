//go:build amd64 && !purego && !race

package engine

import (
	"math/rand"
	"testing"
)

func TestNGNN7CompactL1AVX2(t *testing.T) {
	if !ngnn7HasAVX2 {
		t.Skip("AVX2 unavailable")
	}

	rng := rand.New(rand.NewSource(7))
	edges := [...]int16{-32768, -1, 0, 1, 22, 23, 254, 255, 256, 32767}
	for h := 16; h <= ngnn1MaxHidden; h += 16 {
		us, them := make([]int16, h), make([]int16, h)
		inputs := make([]byte, 2*h)
		weights := make([]int8, len(inputs)*ngnn7L1)
		for trial := 0; trial < 6; trial++ {
			for i := range us {
				us[i] = edges[rng.Intn(len(edges))]
				them[i] = edges[rng.Intn(len(edges))]
				if trial < 2 {
					us[i], them[i] = 32767, 32767
				}
			}
			for i := range weights {
				switch trial {
				case 0:
					weights[i] = -128
				case 1:
					weights[i] = 127
				default:
					weights[i] = int8(rng.Intn(256) - 128)
				}
			}
			ngnn7ActivateGo(inputs[:h], us)
			ngnn7ActivateGo(inputs[h:], them)

			var bias [ngnn7L1]int32
			var want, got [ngnn7L1]byte
			for row := range bias {
				var sum int32
				for i, x := range inputs {
					weightIndex := (i/ngnn7Block*ngnn7L1+row)*ngnn7Block + i%ngnn7Block
					sum += int32(x) * int32(weights[weightIndex])
				}
				// Keep random cases inside the clip window to detect lane
				// ordering errors. Clamp to the legal bias range for long,
				// all-max cases.
				target := int32(128*rng.Intn(127) + 128)
				bias[row] = min(ngnn7BiasLimit, max(-ngnn7BiasLimit, target-sum))
				want[row] = ngnn7Clip(sum + bias[row])
			}
			ngnn7CompactL1AVX2(&us[0], &them[0], h, &weights[0], &bias, &got)
			if got != want {
				t.Fatalf("H%d trial %d: activations %v, want %v", h, trial, got, want)
			}
		}
	}
}
