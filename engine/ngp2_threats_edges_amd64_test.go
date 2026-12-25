//go:build amd64 && amd64.v3 && !purego && !race

package engine

import (
	"math"
	"math/rand"
	"testing"
)

func TestThreatDelta256(t *testing.T) {
	defer func(saved bool) { threatUseVBMI = saved }(threatUseVBMI)
	threatUseVBMI = false
	checkThreatDeltas(t)
}

func TestThreatDelta512(t *testing.T) {
	need512(t, threatUseVBMI, "AVX512_VBMI")
	checkThreatDeltas(t)
}

func TestNGP2MovePSQTMatchesGo(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	extremes := []int32{math.MinInt32, -1, 0, 1, math.MaxInt32}
	for trial := 0; trial < 10_000; trial++ {
		var v [5][ngp2Buckets]int32
		for i := range v {
			for b := range v[i] {
				v[i][b] = int32(rng.Uint32())
				if trial%4 == 0 {
					v[i][b] = extremes[rng.Intn(len(extremes))]
				}
			}
		}
		var got, want [ngp2Buckets]int32
		ngp2MovePSQT(&got, &v[0], &v[1], &v[2], &v[3], &v[4])
		ngp2MovePSQTGo(&want, &v[0], &v[1], &v[2], &v[3], &v[4])
		if got != want {
			t.Fatalf("trial %d: %v, want %v", trial, got, want)
		}
	}
}
