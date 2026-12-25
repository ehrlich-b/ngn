//go:build amd64 && amd64.v3 && !purego && !race

package engine

import (
	"math/rand"
	"slices"
	"testing"
)

type pp3wideThreatKernel func(dst, base []int16, wordRemove, wordAdd []*int16, removed, added []*int8, width int)

// Compare a kernel with the Go loop on 10,000 random row lists. Every fourth
// input uses only the extreme weights, and guards catch writes past the ends.
func checkPP3WideThreatKernel(t *testing.T, h int, kernel pp3wideThreatKernel) {
	const inputs, pool = 10_000, 64
	rng := rand.New(rand.NewSource(20261223))
	var wordRows [2][pool][]int16
	var byteRows [2][pool][]int8
	for extreme := range wordRows {
		for i := 0; i < pool; i++ {
			// Rows start at odd element offsets, so the kernel sees unaligned loads.
			row, small := make([]int16, h+i%7)[i%7:], make([]int8, h+i%13)[i%13:]
			for lane := range row {
				row[lane], small[lane] = int16(rng.Uint32()), int8(rng.Uint32())
				if extreme == 1 {
					row[lane] = []int16{-32768, 32767}[rng.Intn(2)]
					small[lane] = []int8{-128, 127}[rng.Intn(2)]
				}
			}
			wordRows[extreme][i], byteRows[extreme][i] = row, small
		}
	}
	base, back, want := make([]int16, h), make([]int16, h+2), make([]int16, h)
	for input := 0; input < inputs; input++ {
		extreme := b2i(input%4 == 0)
		for lane := range base {
			base[lane] = int16(rng.Uint32())
		}
		var words [2][]*int16
		var bytes [2][]*int8
		for sign := range words {
			for n := rng.Intn(5); n > 0; n-- {
				words[sign] = append(words[sign], &wordRows[extreme][rng.Intn(pool)][0])
			}
			for n := rng.Intn(12); n > 0; n-- {
				bytes[sign] = append(bytes[sign], &byteRows[extreme][rng.Intn(pool)][0])
			}
		}
		back[0], back[h+1] = 12345, -12345
		dst := back[1 : h+1]
		src := base
		if input%3 == 0 {
			copy(dst, base) // In place.
			src = dst
		}
		pp3wideThreatApplyGo(want, base, words[0], words[1], bytes[0], bytes[1], h)
		kernel(dst, src, words[0], words[1], bytes[0], bytes[1], h)
		if !slices.Equal(dst, want) || back[0] != 12345 || back[h+1] != -12345 {
			t.Fatalf("width %d input %d: wrong accumulator or a write past its end", h, input)
		}
	}
}

func TestPP3WideThreatApplyAVX2(t *testing.T) {
	checkPP3WideThreatKernel(t, 768, pp3wideThreatApply)
}

func TestPP3WideThreatApplyAVX512(t *testing.T) {
	need512(t, ngnn16HasAVX512(), "AVX-512F and AVX-512BW")
	checkPP3WideThreatKernel(t, 768, pp3wideThreatApplyAVX512)
	checkPP3WideThreatKernel(t, 1536, pp3wideThreatApplyAVX512)
}
