package engine

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math/rand"
	"reflect"
	"testing"
	"unsafe"
)

func TestNGNNCompactLoaderBound(t *testing.T) {
	for _, tc := range []struct {
		name         string
		bias, weight int16
		want         bool
	}{
		{"upper_exact", 32703, 1, true}, {"upper_over", 32704, 1, false},
		{"lower_exact", -32704, -1, true}, {"lower_over", -32705, -1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := ngnn3TestBytes(16, 8, 8, false)
			// All rows in all buckets: one unit per occupied square in lane0.
			for row := 0; row < 8*768; row++ {
				binary.LittleEndian.PutUint16(data[96+2*row*16:], uint16(tc.weight))
			}
			binary.LittleEndian.PutUint16(data[96+2*8*768*16:], uint16(tc.bias))
			binary.LittleEndian.PutUint32(data[len(data)-4:], crc32.ChecksumIEEE(data[:len(data)-4]))
			n, err := ReadNGNN1(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if n.compactInput != tc.want {
				t.Fatalf("loader compact=%v, want %v", n.compactInput, tc.want)
			}
		})
	}
	if ngnn3TestNetwork(t, 16, true).compactInput {
		t.Fatal("extreme network chose compact accumulators")
	}
}

func TestNGNNCompactKernels(t *testing.T) {
	rng := rand.New(rand.NewSource(2026101006))
	for _, h := range []int{16, 32, 48, 512, 768, 784, 1024, 1040, 1536, 1552, 2048} {
		rows := make([][]int16, 6)
		for k := range rows {
			back := make([]int16, h+2)
			rows[k] = back[1 : h+1] // intentionally unaligned
			for i := range rows[k] {
				rows[k][i] = int16(rng.Uint32())
			}
		}
		src := make([]int16, 2*h+2)[1 : 2*h+1]
		for i := range src {
			src[i] = int16(rng.Uint32())
		}
		for _, alias := range []bool{false, true} {
			for _, kind := range []string{"add", "sub", "move", "castle"} {
				back := make([]int16, 2*h+2)
				back[0], back[len(back)-1] = 12345, -12345
				dst := back[1 : len(back)-1]
				copy(dst, src)
				input := append([]int16(nil), src...)
				if alias {
					input = dst
				}
				want := append([]int16(nil), src...)
				for i := 0; i < h; i++ {
					x := int64(src[i])
					switch kind {
					case "add":
						x += int64(rows[0][i])
					case "sub":
						x -= int64(rows[0][i])
					case "move":
						x += -int64(rows[0][i]) + int64(rows[1][i])
					case "castle":
						x += -int64(rows[0][i]) - int64(rows[1][i]) + int64(rows[2][i]) + int64(rows[3][i])
					}
					want[i] = int16(x)
				}
				switch kind {
				case "add":
					ngnn16AddRow(dst[:h], rows[0])
				case "sub":
					ngnn16SubRow(dst[:h], rows[0])
				case "move":
					ngnn16MoveRows(dst[:h], input[:h], rows[0], rows[1])
				case "castle":
					ngnn16CastleRows(dst[:h], input[:h], rows[0], rows[1], rows[2], rows[3])
				}
				if !reflect.DeepEqual(dst, want) || back[0] != 12345 || back[len(back)-1] != -12345 {
					t.Fatalf("H%d alias%v %s mismatch or guard overwrite", h, alias, kind)
				}
			}
		}
		weights := make([]int16, 2*h)
		var want int64
		for i := range weights {
			weights[i] = int16(rng.Intn(257) - 128)
			x := int64(min(255, max(0, src[i])))
			want += x * x * int64(weights[i])
		}
		if got := ngnn16OutputSmall(src[:h], src[h:], weights); got != want {
			t.Fatalf("H%d output=%d want%d", h, got, want)
		}
	}
}

func TestNGNNCompactPairs(t *testing.T) {
	rng := rand.New(rand.NewSource(20261126))
	for _, width := range []int{16, 32, 48, 512, 768, 784, 1024, 1040, 1536, 1552, 2048} {
		for _, inPlace := range []bool{false, true} {
			for _, capture := range []bool{false, true} {
				t.Run(fmt.Sprintf("H%d/inPlace=%t/capture=%t", width, inPlace, capture), func(t *testing.T) {
					// Offset the buffers by one word to exercise unaligned loads and stores.
					src := make([]int16, 2*width+1)[1:]
					storage := make([]int16, 2*width+2)
					storage[0], storage[len(storage)-1] = 12345, -12345
					dst := storage[1 : len(storage)-1]
					if inPlace {
						src = dst
					}
					for i := range src {
						src[i] = int16(rng.Uint32())
					}
					original := append([]int16(nil), src...)
					rows := [6][]int16{}
					for j := range rows {
						rows[j] = make([]int16, width+1)[1:]
						for i := range rows[j] {
							rows[j][i] = int16(rng.Uint32())
						}
					}
					if capture && ngnn16UseAVX2Pairs && width%32 == 0 {
						ngnn16CapturePairAVX2(dst, src, rows[0], rows[1], rows[2], rows[3], rows[4], rows[5])
					} else if capture {
						ngnn16CapturePair(dst, src, rows[0], rows[1], rows[2], rows[3], rows[4], rows[5])
					} else if ngnn16UseAVX2Pairs && width%32 == 0 {
						ngnn16MovePairAVX2(dst, src, rows[0], rows[2], rows[3], rows[5])
					} else {
						ngnn16MovePair(dst, src, rows[0], rows[2], rows[3], rows[5])
					}
					for i, got := range dst {
						row, lane := 3*(i/width), i%width
						want := int(original[i]) - int(rows[row][lane]) + int(rows[row+2][lane])
						if capture {
							want -= int(rows[row+1][lane])
						}
						if got != int16(want) {
							t.Fatalf("word %d: got %d, want %d", i, got, int16(want))
						}
					}
					if storage[0] != 12345 || storage[len(storage)-1] != -12345 {
						t.Fatal("destination guard overwritten")
					}
					if !inPlace && !reflect.DeepEqual(src, original) {
						t.Fatal("disjoint source modified")
					}
				})
			}
		}
	}
}

func TestNGNNCompactNullGrowth(t *testing.T) {
	n := ngnn3TestNetwork(t, 512, false)
	if !n.compactInput {
		t.Fatal("bounded fixture did not choose compact path")
	}
	pos := newUCIStartingPosition()
	e := ngnn1NewWorker(t, n, pos)
	root := append([]int16(nil), e.nnue.frames[0].compact...)
	var eps []Square
	for ply := 1; ply <= 261; ply++ {
		tr := e.mustPrepareNull(pos)
		ep := pos.MakeNullMove()
		e.mustPushMadeNull(pos, tr, ep)
		eps = append(eps, ep)
		if &e.nnue.frames[ply].compact[0] != &e.nnue.frames[0].compact[0] {
			t.Fatal("null growth lost root alias")
		}
	}
	for _, move := range GenerateLegalMoves(pos) {
		tr := e.mustPrepareMove(pos, move)
		ep, tag, clock, _ := pos.MakeMove(move)
		e.mustPushMadeMove(pos, tr, move, tag, ep, clock)
		ngnn3Assert(t, e, pos)
		if !reflect.DeepEqual(root, e.nnue.frames[0].compact) || &e.nnue.frames[e.depth].compact[0] == &e.nnue.frames[0].compact[0] {
			t.Fatal("real child changed or aliased root")
		}
		e.mustPop()
		pos.UnMakeMove(move, tag, ep, clock)
	}
	for i := len(eps) - 1; i >= 0; i-- {
		e.mustPop()
		pos.UnMakeNullMove(eps[i])
		ngnn3Assert(t, e, pos)
	}
	if len(e.nnue.stack) != 0 || len(e.nnue.compactStack) == 0 {
		t.Fatal("compact path retained wide accumulator stack")
	}
}

func TestNGNNCompactOutputExtremes(t *testing.T) {
	newBuffer := func(words, offset int) []int16 {
		buf := make([]int16, words+32)
		start := int(-uintptr(unsafe.Pointer(&buf[0]))&63)/2 + offset
		return buf[start : start+words]
	}
	rng := rand.New(rand.NewSource(20261126))
	activations := []int16{-32768, -1, 0, 1, 254, 255, 256, 32767}
	for _, h := range []int{16, 32, 48, 64, 80, 96, 112, 768, 1024, 2032, 2048} {
		for _, offset := range []int{0, 1} {
			us, them := newBuffer(h, offset), newBuffer(h, offset)
			weights := newBuffer(2*h, offset)
			check := func(sample int) {
				t.Helper()
				var want int64
				for i := range us {
					x := int64(min(255, max(0, us[i])))
					y := int64(min(255, max(0, them[i])))
					want += x*x*int64(weights[i]) + y*y*int64(weights[h+i])
				}
				got := ngnn16OutputSmall(us, them, weights)
				if got != want {
					t.Fatalf("H%d offset %d sample %d: output %d, want %d", h, offset, sample, got, want)
				}
				t.Logf("output h=%d offset=%d sample=%d sum=%d", h, offset, sample, got)
			}

			// Uniform saturated inputs force the largest positive and negative
			// lane sums, including at H2048. Vary each perspective's weights
			// and the clipping boundaries independently in the other samples.
			for sample, weight := range []int16{-128, 128} {
				for i := range us {
					us[i], them[i] = 32767, 32767
					weights[i], weights[h+i] = weight, weight
				}
				check(sample)
			}
			for sample := 2; sample < 18; sample++ {
				for i := range us {
					us[i] = activations[rng.Intn(len(activations))]
					them[i] = activations[rng.Intn(len(activations))]
					weights[i] = int16(rng.Intn(257) - 128)
					weights[h+i] = int16(rng.Intn(257) - 128)
				}
				check(sample)
			}
		}
	}
}

func TestNGNNCompactLazyRandomLines(t *testing.T) {
	rng := rand.New(rand.NewSource(1104))
	for _, h := range []int{32, 768, 784, 1024, 1040, 1536, 1552} {
		t.Run(fmt.Sprintf("H%d", h), func(t *testing.T) {
			n := ngnn3TestNetwork(t, h, false)
			if !n.compactInput {
				t.Fatal("random network did not select compact accumulators")
			}
			games := 2
			if h == 32 {
				games = 24
			}
			for game := 0; game < games; game++ {
				ngnnCompactRandomLine(t, rng, n)
			}
		})
	}
}

func ngnnCompactRandomLine(t *testing.T, rng *rand.Rand, n *NGNN1Network) {
	pos := newUCIStartingPosition()
	e := ngnn1NewWorker(t, n, pos)
	type undo struct {
		move  Move
		ep    Square
		tag   PositionState
		clock uint8
	}
	var history []undo
	for ply := 0; ply < 100; ply++ {
		moves := GenerateLegalMoves(pos)
		if len(moves) == 0 {
			break
		}
		move := moves[rng.Intn(len(moves))]
		tr := e.mustPrepareMove(pos, move)
		ep, tag, clock, _ := pos.MakeMove(move)
		e.mustPushMadeMove(pos, tr, move, tag, ep, clock)
		history = append(history, undo{move, ep, tag, clock})
		if rng.Intn(4) == 0 {
			ngnn3Assert(t, e, pos)
		}
	}
	for len(history) > 0 {
		if rng.Intn(3) == 0 {
			ngnn3Assert(t, e, pos)
		}
		u := history[len(history)-1]
		history = history[:len(history)-1]
		e.mustPop()
		pos.UnMakeMove(u.move, u.tag, u.ep, u.clock)
	}
	ngnn3Assert(t, e, pos)
}

func TestNGNNCompactSkippedPerspective(t *testing.T) {
	n := ngnn3TestNetwork(t, 64, false)
	pos, err := ParseFEN("4k3/7p/8/8/8/8/P7/3K4 w - - 0 1")
	if err != nil {
		t.Fatal(err)
	}
	w := ngnn1NewWorker(t, n, pos)
	push := func(uci string) {
		t.Helper()
		move, err := ParseUCIMove(pos, uci)
		if err != nil {
			t.Fatal(err)
		}
		tr := w.mustPrepareMove(pos, move)
		ep, tag, clock, _ := pos.MakeMove(move)
		w.mustPushMadeMove(pos, tr, move, tag, ep, clock)
	}
	push("a2a3")
	ancestor := pos.Copy()
	tr := w.mustPrepareNull(pos)
	ep := pos.MakeNullMove()
	w.mustPushMadeNull(pos, tr, ep)
	push("d1e1")
	ngnn3Assert(t, w, pos)
	for _, ply := range []int{1, 2} {
		if got := w.nnue.pending[ply].validMask; got != 0b10 {
			t.Fatalf("ply %d validity = %02b, want Black only", ply, got)
		}
	}
	w.mustPop()
	w.mustPop()
	ngnn3Assert(t, w, ancestor)
	if got := w.nnue.pending[1].validMask; got != compactBoth {
		t.Fatalf("materialized ancestor validity = %02b", got)
	}
}
