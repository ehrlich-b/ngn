//go:build amd64 && !purego && !race

package engine

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"hash"
	"math/rand"
	"os"
	"strings"
	"testing"
	"unsafe"
)

func checkNGP2Head(t *testing.T, digest hash.Hash, head *ngp2Head, us, them []int32, diff int64, id int) {
	t.Helper()
	var wantL1 [ngp2L1 - 1]byte
	want := ngp2PositionalGo(head, us, them, &wantL1)
	wantScore := ngp2EvaluateGo(head, us, them, diff)
	var compactUs, compactThem [ngnn1MaxHidden]int16
	for i := range us {
		compactUs[i] = int16(min(254, max(0, us[i])))
		compactThem[i] = int16(min(254, max(0, them[i])))
	}
	modes := [...]struct {
		us, them unsafe.Pointer
	}{
		{unsafe.Pointer(&us[0]), unsafe.Pointer(&them[0])},
		{unsafe.Pointer(&compactUs[0]), unsafe.Pointer(&compactThem[0])},
		{unsafe.Pointer(&compactUs[0]), unsafe.Pointer(&compactThem[0])},
		{unsafe.Pointer(&compactUs[0]), unsafe.Pointer(&compactThem[0])},
	}
	for mode, acc := range modes {
		if mode == ngp2CompactVNNI && !ngnn7UseAVX512VNNI {
			continue
		}
		if mode == ngp2CompactAVXVNNI && !ngp2UseAVXVNNI {
			continue
		}
		var l1 [ngp2L1 - 1]byte
		got := ngp2HeadSIMD(head, acc.us, acc.them, len(us), &l1, uint8(mode))
		if got != want || l1 != wantL1 || ngp2RawScore(got, diff) != wantScore {
			t.Fatalf("width=%d case=%d mode=%d: positional/L1 %d/%v, want %d/%v", len(us), id, mode, got, l1, want, wantL1)
		}
		var raw [8]byte
		binary.LittleEndian.PutUint64(raw[:], uint64(got))
		digest.Write(raw[:])
		digest.Write(l1[:])
	}
}

func TestNGP2HeadTwoPassParity(t *testing.T) {
	if !ngnn7HasAVX2 {
		t.Skip("AVX2 required")
	}
	rng := rand.New(rand.NewSource(203))
	digest := sha256.New()
	for _, width := range []int{64, 192, 1280} {
		head := ngp2Head{l1Weight: make([]int8, ngp2L1*width), skipWeight: 4096}
		for i := range head.l1Weight {
			head.l1Weight[i] = int8(rng.Intn(21) - 10)
		}
		for i := range head.l2Weight {
			head.l2Weight[i] = int8(rng.Intn(21) - 10)
		}
		for i := range head.outputWeight {
			head.outputWeight[i] = int8(rng.Intn(21) - 10)
		}
		us, them := make([]int32, width), make([]int32, width)
		for trial := 0; trial < 36_000; trial++ {
			for i := range us {
				switch trial {
				case 0:
					us[i], them[i] = 0, 0
				case 1:
					us[i], them[i] = 254, 254
				default:
					if trial < 10 {
						var value int32
						if (i%(width/2))%32/4 == trial-2 {
							value = 254
						}
						us[i], them[i] = value, value
					} else {
						us[i] = int32(rng.Intn(503) - 150)
						them[i] = int32(rng.Intn(503) - 150)
					}
				}
			}
			checkNGP2Head(t, digest, &head, us, them, int64(trial)-18_000, trial)
		}
	}
	t.Logf("synthetic 108000 widths=64,192,1280 sha256=%x", digest.Sum(nil))
}

func TestNGP2HeadBookParity(t *testing.T) {
	netPath, bookPath := os.Getenv("NGP2_PARITY_NET"), os.Getenv("NGP2_PARITY_BOOK")
	if netPath == "" || bookPath == "" || !ngnn7HasAVX2 {
		t.Skip("requires an NGP2 network, opening book, and AVX2")
	}
	net, err := LoadNGNN1(netPath)
	if err != nil {
		t.Fatal(err)
	}
	if net.ngp2 == nil {
		t.Fatal("expected an NGP2 network")
	}
	book, err := os.Open(bookPath)
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	s := ngnn1State{network: net}
	digest := sha256.New()
	lines := bufio.NewScanner(book)
	for i := 0; i < 1000; i++ {
		if !lines.Scan() {
			t.Fatalf("missing book line %d: %v", i+1, lines.Err())
		}
		pos := newUCIStartingPosition()
		for _, token := range strings.Fields(lines.Text()) {
			move, err := ParseUCIMove(pos, token)
			if err != nil {
				t.Fatalf("book line %d: %v", i+1, err)
			}
			pos.GameMakeMove(move)
		}
		s.reset(pos)
		acc := s.at(0)
		us, them := acc[:net.hidden], acc[net.hidden:]
		white, black := 0, 1
		if pos.Turn() == Black {
			us, them = them, us
			white, black = 1, 0
		}
		bucket := net.bucket(pos)
		var diff int64
		if s.psqtStack != nil {
			psqt := &s.psqtStack[s.frames[0].slot]
			diff = int64(psqt[white][bucket]) - int64(psqt[black][bucket])
		}
		checkNGP2Head(t, digest, &net.ngp2.heads[bucket], us, them, diff, i)
	}
	t.Logf("book 1000 width=%d sha256=%x", net.hidden, digest.Sum(nil))
}

// need512 skips a test on processors without what it needs. With
// NGN_TEST_AVX512=1 it fails instead, so a run meant for the 512-bit code
// can't pass by skipping it.
func need512(t *testing.T, live bool, name string) {
	t.Helper()
	if live {
		return
	}
	if os.Getenv("NGN_TEST_AVX512") == "1" {
		t.Fatal("this processor lacks " + name)
	}
	t.Skip("this processor lacks " + name)
}

// Compact accumulators reach the kernels unclipped, so cover both signs and
// the ends of the word range, with weights that include both extremes.
func TestNGP2HeadRawCompactInputs(t *testing.T) {
	for _, kernel := range []struct {
		name string
		mode uint8
		live bool
	}{
		{"AVX2", ngp2CompactAVX2, ngnn7HasAVX2},
		{"AVX-VNNI", ngp2CompactAVXVNNI, ngp2UseAVXVNNI},
		{"AVX512_VNNI", ngp2CompactVNNI, ngnn7UseAVX512VNNI},
	} {
		t.Run(kernel.name, func(t *testing.T) {
			if kernel.mode == ngp2CompactVNNI {
				need512(t, kernel.live, kernel.name)
			} else if !kernel.live {
				t.Skip("this processor lacks " + kernel.name)
			}
			checkRawCompactInputs(t, kernel.mode)
		})
	}
}

func checkRawCompactInputs(t *testing.T, mode uint8) {
	rng := rand.New(rand.NewSource(1223))
	ends := [...]int16{-32768, -32767, -255, -254, -1, 0, 1, 2, 22, 23, 126, 127, 128, 253, 254, 255, 256, 32766, 32767}
	weight := func(kind int) int8 {
		switch kind {
		case 0:
			return []int8{-128, 127}[rng.Intn(2)]
		case 1:
			return -128
		case 2:
			return 127
		}
		return int8(rng.Intn(256) - 128)
	}
	var random [4096]int16
	for _, width := range []int{64, 192, 768} {
		for trial := 0; trial < 12_000; trial += 400 {
			kind := trial / 400 % 6
			head := ngp2Head{l1Weight: make([]int8, ngp2L1*width), skipWeight: int32(rng.Intn(16384) - 8192), outputBias: int32(rng.Intn(1<<20) - 1<<19)}
			for i := range head.l1Weight {
				head.l1Weight[i] = weight(kind)
			}
			for i := range head.l2Weight {
				head.l2Weight[i] = weight(kind)
			}
			for i := range head.l1Bias {
				head.l1Bias[i] = int32(rng.Intn(1<<16) - 1<<15)
			}
			for i := range head.l2Bias {
				head.l2Bias[i] = int32(rng.Intn(1<<16) - 1<<15)
				head.outputWeight[i] = weight(kind)
			}
			for i := range random {
				switch rng.Intn(8) {
				case 0:
					random[i] = ends[rng.Intn(len(ends))]
				case 1:
					random[i] = int16(rng.Uint32())
				default:
					random[i] = int16(rng.Intn(400) - 200)
				}
			}
			for input := 0; input < 400; input++ {
				us, them := random[rng.Intn(4096-width):][:width], random[rng.Intn(4096-width):][:width]
				var wantL1 [ngp2L1 - 1]byte
				want := ngp2PositionalCompactGo(&head, us, them, &wantL1)
				var l1 [ngp2L1 - 1]byte
				if got := ngp2HeadSIMD(&head, unsafe.Pointer(&us[0]), unsafe.Pointer(&them[0]), width, &l1, mode); got != want || l1 != wantL1 {
					t.Fatalf("width %d trial %d input %d: %d %v, want %d %v", width, trial, input, got, l1, want, wantL1)
				}
			}
		}
	}
}
