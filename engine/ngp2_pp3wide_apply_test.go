package engine

import (
	"math/rand"
	"slices"
	"testing"
)

// The pair sum is updated in place by the live row kernel. Compare it with
// plain additions, including rows of the largest and smallest weights.
func TestPP3WideCompactApplyMatchesGo(t *testing.T) {
	const width = 128
	rng := rand.New(rand.NewSource(1223))
	n := &NGNN1Network{hidden: width, ngp2: &ngp2Network{pp3wide: make([]int16, pp3wideRows*width)}}
	ends := []int16{-32768, -32767, -1, 0, 1, 32766, 32767}
	for i := range n.ngp2.pp3wide {
		n.ngp2.pp3wide[i] = int16(rng.Uint32())
		if i/width%3 == 0 {
			n.ngp2.pp3wide[i] = ends[rng.Intn(len(ends))]
		}
	}
	var pp pp3wideCompactState
	board := func() (pawns pp3widePawns) {
		for i := rng.Intn(17); i > 0; i-- {
			sq, color := 8+rng.Intn(48), rng.Intn(2)
			if (pawns[0]|pawns[1])&(1<<sq) == 0 {
				pawns[color] |= 1 << sq
			}
		}
		return pawns
	}
	got, want := make([]int16, width), make([]int16, width)
	rows := 0
	for trial := 0; trial < 10_000; trial++ {
		before, after, orient := board(), board(), uint8(trial%4)
		for i := range got {
			got[i] = int16(rng.Uint32())
		}
		copy(want, got)
		n.pp3wideDelta(before, after, int(orient/2), orient%2*7, func(row []int16, add bool) {
			rows++
			for i, w := range row {
				if add {
					want[i] += w
				} else {
					want[i] -= w
				}
			}
		})
		pp.apply(n, got, before, after, (before[0]^after[0])|(before[1]^after[1]), orient)
		if !slices.Equal(got, want) {
			t.Fatalf("trial %d orient %d: %v -> %v differs", trial, orient, before, after)
		}
	}
	if rows < 100_000 {
		t.Fatalf("only %d rows", rows)
	}
}
