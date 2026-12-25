//go:build amd64 && amd64.v3 && !purego && !race

package engine

import (
	"math/rand"
	"slices"
	"testing"
)

// The row and output kernels that other networks and the fallback paths use,
// each against plain Go on 10,000 random inputs. Every fourth input uses only
// the ends of each range. The buffers aren't aligned.
func TestVectorRowsMatchGo(t *testing.T) {
	const h, inputs, pool = 768, 10_000, 32
	rng := rand.New(rand.NewSource(20261225))
	var words [2][pool][]int16
	for extreme := range words {
		for i := range words[extreme] {
			words[extreme][i] = make([]int16, h+i%5)[i%5:]
			for lane := range words[extreme][i] {
				words[extreme][i][lane] = int16(rng.Uint32())
				if extreme == 1 {
					words[extreme][i][lane] = []int16{-32768, 32767}[rng.Intn(2)]
				}
			}
		}
	}
	small := make([]int16, 2*h+1)[1:]
	acc16, acc32 := make([]int16, 2*h+1)[1:], make([]int32, 2*h+1)[1:]
	back16, back32 := make([]int16, 2*h+2), make([]int32, 2*h+2)
	got16, got32 := back16[1:2*h+1], back32[1:2*h+1]
	want16, want32 := make([]int16, 2*h), make([]int32, 2*h)
	for input := 0; input < inputs; input++ {
		var r [8][]int16
		for i := range r {
			r[i] = words[b2i(input%4 == 0)][rng.Intn(pool)]
		}
		shift := rng.Intn(17)
		for lane := range acc16 {
			x := rng.Uint32()
			acc16[lane], acc32[lane] = int16(x), int32(x)>>shift
			small[lane] = int16(x>>16)%129*int16(b2i(input%4 != 0)) + 128*int16(b2i(input%4 == 0))*(int16(x>>31)*2-1)
		}
		// Each side of the accumulator gets its own rows: signs, then rows.
		type change struct {
			name  string
			sides int
			sub   [2][]int
			add   [2][]int
			run16 func(dst, src []int16)
			run32 func(dst, src []int32)
		}
		for _, c := range []change{
			{"add", 1, [2][]int{}, [2][]int{{0}},
				func(d, s []int16) { copy(d, s); ngnn16AddRow(d, r[0]) }, func(d, s []int32) { copy(d, s); ngnn1AddRow(d, r[0]) }},
			{"subtract", 1, [2][]int{{0}}, [2][]int{},
				func(d, s []int16) { copy(d, s); ngnn16SubRow(d, r[0]) }, func(d, s []int32) { copy(d, s); ngnn1SubRow(d, r[0]) }},
			{"move", 1, [2][]int{{0}}, [2][]int{{1}},
				func(d, s []int16) { ngnn16MoveRows(d, s, r[0], r[1]) }, func(d, s []int32) { ngnn1MoveRows(d, s, r[0], r[1]) }},
			{"capture", 1, [2][]int{{0, 1}}, [2][]int{{2}},
				nil, func(d, s []int32) { ngnn1CaptureRows(d, s, r[0], r[1], r[2]) }},
			{"castle", 1, [2][]int{{0, 1}}, [2][]int{{2, 3}},
				func(d, s []int16) { ngnn16CastleRows(d, s, r[0], r[1], r[2], r[3]) }, func(d, s []int32) { ngnn1CastleRows(d, s, r[0], r[1], r[2], r[3]) }},
			{"move pair", 2, [2][]int{{0}, {2}}, [2][]int{{1}, {3}},
				func(d, s []int16) { ngnn16MovePair(d, s, r[0], r[1], r[2], r[3]) }, func(d, s []int32) { ngnn1MovePair(d, s, r[0], r[1], r[2], r[3]) }},
			{"move pair, AVX2", 2, [2][]int{{0}, {2}}, [2][]int{{1}, {3}},
				func(d, s []int16) { ngnn16MovePairAVX2(d, s, r[0], r[1], r[2], r[3]) }, nil},
			{"capture pair", 2, [2][]int{{0, 1}, {3, 4}}, [2][]int{{2}, {5}},
				func(d, s []int16) { ngnn16CapturePair(d, s, r[0], r[1], r[2], r[3], r[4], r[5]) }, func(d, s []int32) { ngnn1CapturePair(d, s, r[0], r[1], r[2], r[3], r[4], r[5]) }},
			{"capture pair, AVX2", 2, [2][]int{{0, 1}, {3, 4}}, [2][]int{{2}, {5}},
				func(d, s []int16) { ngnn16CapturePairAVX2(d, s, r[0], r[1], r[2], r[3], r[4], r[5]) }, nil},
		} {
			n := c.sides * h
			copy(want16, acc16)
			copy(want32, acc32)
			for side := 0; side < c.sides; side++ {
				a, b := want16[side*h:][:h], want32[side*h:][:h]
				for _, i := range c.sub[side] {
					for lane, w := range r[i] {
						a[lane] -= w
						b[lane] -= int32(w)
					}
				}
				for _, i := range c.add[side] {
					for lane, w := range r[i] {
						a[lane] += w
						b[lane] += int32(w)
					}
				}
			}
			back16[0], back16[n+1], back32[0], back32[n+1] = 12345, -12345, 12345, -12345
			if c.run16 != nil {
				c.run16(got16[:n], acc16[:n])
				if !slices.Equal(got16[:n], want16[:n]) || back16[0] != 12345 || back16[n+1] != -12345 {
					t.Fatalf("input %d: 16-bit %s differs", input, c.name)
				}
			}
			if c.run32 != nil {
				c.run32(got32[:n], acc32[:n])
				if !slices.Equal(got32[:n], want32[:n]) || back32[0] != 12345 || back32[n+1] != -12345 {
					t.Fatalf("input %d: 32-bit %s differs", input, c.name)
				}
			}
		}
		pp3wideThreatApplyGo(want32[:h], acc32[:h], []*int16{&r[0][0], &r[1][0]}, []*int16{&r[2][0]}, nil, nil, h)
		pp3wideThreatApply32AVX2(got32[:h], acc32[:h], []*int16{&r[0][0], &r[1][0]}, []*int16{&r[2][0]}, nil, nil, h)
		if !slices.Equal(got32[:h], want32[:h]) {
			t.Fatalf("input %d: 32-bit row list differs", input)
		}

		var sum16, sum32, dot int64
		for lane, w := range small[:2*h] {
			x, y := int64(min(ngnn1QA, max(0, int(acc16[lane])))), int64(min(ngnn1QA, max(0, int(acc32[lane]))))
			sum16 += x * x * int64(w)
			sum32 += y * y * int64(w)
			if lane < h {
				dot += y * y * int64(r[0][lane])
			}
		}
		if got := ngnn16OutputSmall(acc16[:h], acc16[h:2*h], small[:2*h]); got != sum16 {
			t.Fatalf("input %d: 16-bit output %d, want %d", input, got, sum16)
		}
		if got := ngnn1OutputSmall(acc32[:h], acc32[h:2*h], small[:2*h]); got != sum32 {
			t.Fatalf("input %d: 32-bit output %d, want %d", input, got, sum32)
		}
		if got := ngnn1Dot(acc32[:h], r[0]); got != dot {
			t.Fatalf("input %d: dot %d, want %d", input, got, dot)
		}
	}
}

// The heads of the two older network formats, with the same number of inputs.
func TestVectorHeadsMatchGo(t *testing.T) {
	const h, inputs = 128, 10_000
	rng := rand.New(rand.NewSource(20261226))
	ends := []int16{-32768, -1, 0, 1, 126, 127, 253, 254, 255, 256, 32767}
	us, them := make([]int16, h), make([]int16, h)
	wide, wide2 := make([]int32, h), make([]int32, h)
	got, want := make([]byte, h), make([]byte, h)
	features, weights := make([]byte, 2*h), make([]int8, 2*h)
	head := ngnn7Head{l1: make([]int8, 2*h*ngnn7L1)}
	for input := 0; input < inputs; input++ {
		weight := func() int8 {
			if input%4 == 0 {
				return []int8{-128, 127}[rng.Intn(2)]
			}
			return int8(rng.Uint32())
		}
		for lane := range us {
			us[lane], them[lane] = int16(rng.Intn(512)-128), int16(rng.Intn(512)-128)
			if input%4 == 0 {
				us[lane], them[lane] = ends[rng.Intn(len(ends))], ends[rng.Intn(len(ends))]
			}
			wide[lane], wide2[lane] = int32(us[lane]), int32(them[lane])
		}
		pairedActivateCompactGo(want, us, them)
		pairedActivateCompactAVX2(&got[0], &us[0], &them[0], h)
		if !slices.Equal(got, want) {
			t.Fatalf("input %d: compact pairs differ", input)
		}
		pairedActivateGo(want, wide, wide2)
		pairedActivateAVX2(&got[0], &wide[0], &wide2[0], h)
		if !slices.Equal(got, want) {
			t.Fatalf("input %d: wide pairs differ", input)
		}
		for i := range weights {
			weights[i] = weight()
		}
		ngnn7ActivateGo(features[:h], us)
		ngnn7ActivateGo(features[h:], them)
		ngnn7ActivateAVX2(&got[0], &us[0], h)
		if !slices.Equal(got, features[:h]) {
			t.Fatalf("input %d: activation differs", input)
		}
		if a, b := pairedDotAVX2(&features[0], &weights[0], 2*h), pairedDotGo(features, weights); a != b {
			t.Fatalf("input %d: dot %d, want %d", input, a, b)
		}
		for i := range head.l1 {
			head.l1[i] = weight()
		}
		for i := range head.l1Bias {
			head.l1Bias[i] = int32(rng.Intn(1<<16) - 1<<15)
		}
		for i := range head.l2 {
			head.l2[i] = weight()
		}
		for i := range head.l2Bias {
			head.l2Bias[i], head.output[i] = int32(rng.Intn(1<<16)-1<<15), weight()
		}
		score := head.evaluateGo(features)
		if a := head.evaluateAVX2(features); a != score {
			t.Fatalf("input %d: head %d, want %d", input, a, score)
		}
		var a1 [ngnn7L1]byte
		ngnn7CompactL1AVX2(&us[0], &them[0], h, &head.l1[0], &head.l1Bias, &a1)
		if a := head.evaluateOutputAVX2(&a1); a != score {
			t.Fatalf("input %d: compact head %d, want %d", input, a, score)
		}
		if ngnn7UseAVX512VNNI {
			a1 = [ngnn7L1]byte{}
			ngnn7CompactL1AVX512(&us[0], &them[0], h, &head.l1[0], &head.l1Bias, &a1)
			if a := head.evaluateOutputAVX2(&a1); a != score {
				t.Fatalf("input %d: 512-bit head %d, want %d", input, a, score)
			}
		}
	}
}
