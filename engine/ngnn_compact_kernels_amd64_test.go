//go:build amd64 && amd64.v3 && !purego && !race

package engine

import (
	"fmt"
	"math/rand"
	"os"
	"slices"
	"testing"
)

func TestNGNNCompactDispatch(t *testing.T) {
	expected := ngnn16HasAVX512() && os.Getenv("NGN_FORCE_AVX2") != "1"
	if want := os.Getenv("NGN_TEST_AVX512"); want != "" {
		expected = want == "1"
	}
	if ngnn16UseAVX512 != expected {
		t.Fatalf("AVX-512 dispatch = %t, want %t", ngnn16UseAVX512, expected)
	}
}

func TestNGNNCompactBatchedRefresh(t *testing.T) {
	need512(t, ngnn16UseAVX512, "AVX-512F and AVX-512BW, or they are switched off")
	rng := rand.New(rand.NewSource(20261122))
	for _, h := range []int{16, 32, 768, 784, 1024, 1040, 1536, 1552, 2048} {
		t.Run(fmt.Sprintf("H%d", h), func(t *testing.T) {
			for _, counts := range [][2]int{{0, 0}, {0, 32}, {1, 0}, {3, 4}, {64, 64}} {
				back := make([]int16, h+2)
				back[0], back[h+1] = 12345, -12345
				acc := back[1 : h+1]
				for i := range acc {
					acc[i] = int16(rng.Uint32())
				}
				want := slices.Clone(acc)
				removed, added := make([]*int16, counts[0]), make([]*int16, counts[1])
				for side, rows := range [][]*int16{removed, added} {
					sign := int16(2*side - 1)
					for j := range rows {
						row := make([]int16, h+1)[1:]
						rows[j] = &row[0]
						for i := range row {
							row[i] = int16(rng.Uint32())
							want[i] += sign * row[i]
						}
					}
				}
				ngnn16RefreshRowsAVX512(acc, removed, added)
				if !slices.Equal(acc, want) || back[0] != 12345 || back[h+1] != -12345 {
					t.Fatalf("rows %v: accumulator mismatch or guard overwrite", counts)
				}
			}
		})
	}
}

// Compare the list kernel of this processor, and the 256-bit one everywhere,
// with single Go loops on 10,000 random lists. Every fourth list holds only the
// largest and smallest weights.
func TestNGNNRefreshRowsLists(t *testing.T) {
	const h, inputs, pool = 768, 10_000, 64
	rng := rand.New(rand.NewSource(20261224))
	var rows [2][pool][]int16
	for i := 0; i < pool; i++ {
		for extreme := range rows {
			row := make([]int16, h+i%7)[i%7:]
			for lane := range row {
				row[lane] = int16(rng.Uint32())
				if extreme == 1 {
					row[lane] = []int16{-32768, 32767}[rng.Intn(2)]
				}
			}
			rows[extreme][i] = row
		}
	}
	kernels := map[string]func(acc []int16, removed, added []*int16){
		"dispatch": ngnn16RefreshRows,
		"AVX2": func(acc []int16, removed, added []*int16) {
			pp3wideThreatApply(acc, acc, removed, added, nil, nil, len(acc))
		},
	}
	if ngnn16UseAVX512 {
		// The dispatcher picks this one for widths that aren't multiples of 768.
		kernels["AVX-512, any width"] = ngnn16RefreshRowsAVX512
	}
	start, want := make([]int16, h), make([]int16, h)
	for input := 0; input < inputs; input++ {
		for lane := range start {
			start[lane] = int16(rng.Uint32())
		}
		copy(want, start)
		var lists [2][]*int16
		for side := range lists {
			for n := rng.Intn(20); n > 0; n-- {
				row := rows[b2i(input%4 == 0)][rng.Intn(pool)]
				lists[side] = append(lists[side], &row[0])
				for lane, w := range row {
					want[lane] += int16(2*side-1) * w
				}
			}
		}
		for name, kernel := range kernels {
			back := make([]int16, h+2)
			back[0], back[h+1] = 12345, -12345
			acc := back[1 : h+1]
			copy(acc, start)
			kernel(acc, lists[0], lists[1])
			if !slices.Equal(acc, want) || back[0] != 12345 || back[h+1] != -12345 {
				t.Fatalf("%s input %d: wrong accumulator or a write past its end", name, input)
			}
		}
	}
}
