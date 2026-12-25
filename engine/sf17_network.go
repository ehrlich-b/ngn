//go:build ngn_diag_sfnet && !ngn_candidate

package engine

// Stockfish 17 NNUE format and arithmetic adapted from the Stockfish developers
// (see Stockfish AUTHORS), distributed under GPL-3.0-or-later. References below
// are relative to Stockfish's sf_17 src directory.

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"math/bits"
	"os"
	"slices"
)

const sf17Available = true
const sf17DefaultScalePct = "26.316164663403352"

// Allow fixed-node throughput probes to keep searching after a verified mate.
var sf17FullNodeBudget = os.Getenv("NGN_DIAG_SFNET_FULL_NODE_BUDGET") == "1"

const (
	// nnue/features/half_ka_v2_hm.h:41-75; types.h:191-210.
	sf17Squares  = 64
	sf17Rows     = 11 * sf17Squares
	sf17Contexts = sf17Squares / 2
	sf17Features = sf17Rows * sf17Contexts

	// nnue/nnue_architecture.h:42-63.
	sf17PSQT = 8
	sf17L2   = 15
	sf17L3   = 32
	// nnue/nnue_architecture.h:45 reserves this L1 width for the small net.
	sf17SmallWidth = 128

	// nnue/nnue_common.h:51-77; nnue/nnue_feature_transformer.h:281-302,432-439;
	// nnue/nnue_architecture.h:125-129; nnue/layers/clipped_relu.h:157.
	sf17Version       = 0x7AF32F20
	sf17BlockMagic    = "COMPRESSED_LEB128"
	sf17Alignment     = 32
	sf17WeightFactor  = 2
	sf17ClipInput     = 127 * sf17WeightFactor
	sf17PairDivisor   = 512
	sf17WeightBits    = 6
	sf17ClipOutput    = 127
	sf17OutputDivisor = 16
	sf17SkipScale     = 600
)

type sf17Network struct {
	width        int
	outputScale  float64
	kingMap      [sf17Squares]uint8
	bias, weight []int16
	psqt         [][sf17PSQT]int32
	stacks       [sf17PSQT]sf17Stack
}

type sf17Stack struct {
	firstBias   [sf17L2 + 1]int32
	firstWeight []int8 // Transposed in memory, one column of outputs per input.
	secondBias  [sf17L3]int32
	second      [sf17L3][sf17Alignment]int8
	lastBias    int32
	last        [sf17L3]int8
}

func validateSF17Spec(s EvalSpec) error {
	// L1 is a template parameter (nnue/nnue_architecture.h:52-63), split
	// in two (nnue/nnue_feature_transformer.h:432-439). Each transformer
	// weight needs at least one byte in a uint32-sized compressed block
	// (nnue/nnue_common.h:223-251). Decoded int16 weights must fit a Go slice.
	const maxWidth = min(math.MaxUint32/sf17Features, (math.MaxInt/2)/sf17Features)
	if s.Features != "halfkav2_hm" || s.KingBuckets != sf17Contexts || len(s.KingBucketMap) != sf17Squares ||
		len(s.Widths) != 4 || s.Widths[0] < 2 || s.Widths[0] > maxWidth || s.Widths[0]%2 != 0 ||
		!slices.Equal(s.Widths[1:], []int{sf17L2, sf17L3, 1}) ||
		!slices.Equal(s.Activations, []string{"pairwise", "screlu+crelu", "crelu"}) ||
		s.PSQTBuckets != sf17PSQT || s.Stacks != sf17PSQT || s.StackRule != "sf17-piece-count" ||
		!slices.Equal(s.Quantization, []int{sf17WeightFactor, sf17ClipInput, sf17PairDivisor, sf17WeightBits, sf17ClipOutput, sf17OutputDivisor, sf17SkipScale}) ||
		s.Encoding != "sf17-leb128" || s.OutputScale <= 0 || s.OutputScale > 100 {
		return fmt.Errorf("EvalSpec: invalid sf17-layer-stack architecture")
	}
	if s.Widths[0] == sf17SmallWidth {
		return fmt.Errorf("EvalSpec: the Stockfish 17 small net is unsupported by the big-net diagnostic")
	}
	// nnue/features/half_ka_v2_hm.h:77-118, white a1..h8; black flips ranks.
	for sq, b := range s.KingBucketMap {
		file := sq % 8
		if int(b) != (7-sq/8)*4+min(file, 7-file) {
			return fmt.Errorf("EvalSpec: invalid HalfKAv2_hm king bucket at square %d", sq)
		}
	}
	return nil
}

func (n *sf17Network) scale() float64 { return n.outputScale }

func sf17Hashes(width int) (transformer, stack uint32) {
	// nnue/features/half_ka_v2_hm.h:70-71; nnue/nnue_feature_transformer.h:222-225.
	transformer = 0x7f234cb8 ^ uint32(width*2)
	// nnue/nnue_architecture.h:65-77; nnue/layers/affine_transform.h:144-150;
	// nnue/layers/affine_transform_sparse_input.h:159-165; nnue/layers/clipped_relu.h:48-53.
	affine := func(h uint32, outputs int) uint32 {
		return (0xCC03DAE4 + uint32(outputs)) ^ bits.RotateLeft32(h, -1)
	}
	stack = 0xEC42E90D ^ uint32(width*2)
	stack = affine(stack, sf17L2+1) + 0x538D24C7
	stack = affine(stack, sf17L3) + 0x538D24C7
	stack = affine(stack, 1)
	return
}

func loadSF17Weights(spec EvalSpec, path string) (*sf17Network, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readSF17File(spec, f)
}

func readSF17File(spec EvalSpec, f *os.File) (*sf17Network, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() < int64(spec.Widths[0])*sf17Features {
		return nil, fmt.Errorf("SF17 weights: file is too small for L1 width %d", spec.Widths[0])
	}
	n, err := readSF17Weights(bufio.NewReader(f), spec)
	if err != nil {
		return nil, fmt.Errorf("SF17 weights: %w", err)
	}
	return n, nil
}

func readSF17Weights(r *bufio.Reader, spec EvalSpec) (*sf17Network, error) {
	width := spec.Widths[0]
	transformer, stack := sf17Hashes(width)
	// nnue/network.cpp:90-97,380-395,412-426; nnue/network.h:100.
	var header [3]uint32
	if err := binary.Read(r, binary.LittleEndian, &header); err != nil {
		return nil, err
	}
	if header[0] != sf17Version || header[1] != transformer^stack {
		return nil, fmt.Errorf("invalid version or architecture hash")
	}
	// nnue/network.cpp:385-394,403-406: the uint32 length field sets
	// an exclusive 4 GiB bound (Stockfish can encode at most 4 GiB - 1).
	// Stream the opaque bytes without allocating a description buffer.
	if _, err := io.CopyN(io.Discard, r, int64(header[2])); err != nil {
		return nil, fmt.Errorf("read network description: %w", err)
	}
	checkHash := func(want uint32) error {
		var got uint32
		if err := binary.Read(r, binary.LittleEndian, &got); err != nil {
			return err
		}
		if got != want {
			return fmt.Errorf("component hash %08x, expected %08x", got, want)
		}
		return nil
	}
	if err := checkHash(transformer); err != nil {
		return nil, err
	}

	n := &sf17Network{width: width, outputScale: spec.OutputScale}
	copy(n.kingMap[:], spec.KingBucketMap)
	// nnue/nnue_feature_transformer.h:281-314: signed-LEB bias, row-major
	// weights, then row-major PSQT. The file uses scalar order; SIMD packing
	// permutations in Stockfish are undone by its writer.
	var err error
	if n.bias, err = sf17ReadWords(r, width); err != nil {
		return nil, err
	}
	if n.weight, err = sf17ReadWords(r, width*sf17Features); err != nil {
		return nil, err
	}
	n.psqt = make([][sf17PSQT]int32, sf17Features)
	if err := sf17ReadBlock(r, sf17Features*sf17PSQT, 32, func(i int, v int32) {
		n.psqt[i/sf17PSQT][i%sf17PSQT] = v
	}); err != nil {
		return nil, err
	}
	for i := range n.stacks {
		if err := checkHash(stack); err != nil {
			return nil, err
		}
		if err := n.stacks[i].read(r, width); err != nil {
			return nil, err
		}
	}
	if _, err := r.ReadByte(); err != io.EOF {
		return nil, fmt.Errorf("trailing data or read error")
	}
	return n, nil
}

func sf17ReadWords(r *bufio.Reader, count int) ([]int16, error) {
	words := make([]int16, count)
	err := sf17ReadBlock(r, count, 16, func(i int, v int32) { words[i] = int16(v * sf17WeightFactor) })
	return words, err
}

func sf17ReadBlock(r *bufio.Reader, count, width int, write func(int, int32)) error {
	// nnue/nnue_common.h:61-62,169-215: magic, LE length, signed 7-bit groups.
	var magic [len(sf17BlockMagic)]byte
	if _, err := io.ReadFull(r, magic[:]); err != nil {
		return err
	}
	if string(magic[:]) != sf17BlockMagic {
		return fmt.Errorf("invalid compressed block magic")
	}
	var length uint32
	if err := binary.Read(r, binary.LittleEndian, &length); err != nil {
		return err
	}
	groups := (width + 6) / 7
	if int64(length) < int64(count) || int64(length) > int64(count)*int64(groups) {
		return fmt.Errorf("invalid compressed block length %d for %d words", length, count)
	}
	for i := 0; i < count; i++ {
		var value int64
		for shift := 0; ; shift += 7 {
			if length == 0 || shift >= width {
				return fmt.Errorf("unterminated signed LEB128 word")
			}
			b, err := r.ReadByte()
			if err != nil {
				return err
			}
			length--
			value |= int64(b&0x7f) << shift
			if b&0x80 == 0 {
				if b&0x40 != 0 {
					value -= 1 << (shift + 7)
				}
				break
			}
		}
		if limit := int64(1) << (width - 1); value < -limit || value >= limit {
			return fmt.Errorf("signed LEB128 word overflows int%d", width)
		}
		write(i, int32(value))
	}
	if length != 0 {
		return fmt.Errorf("trailing compressed block data")
	}
	return nil
}

func (s *sf17Stack) read(r io.Reader, width int) error {
	// nnue/nnue_architecture.h:58-63,81-84; nnue/layers/affine_transform.h:137-170;
	// nnue/layers/affine_transform_sparse_input.h:146-185.
	// Each affine layer starts with LE int32 biases then output-major int8
	// rows padded to MaxSimdWidth. Activations have no stored parameters.
	stride := (width + sf17Alignment - 1) &^ (sf17Alignment - 1)
	if err := binary.Read(r, binary.LittleEndian, &s.firstBias); err != nil {
		return err
	}
	s.firstWeight = make([]int8, (sf17L2+1)*width)
	row := make([]byte, stride)
	for out := range s.firstBias {
		if _, err := io.ReadFull(r, row); err != nil {
			return err
		}
		for in, weight := range row[:width] {
			s.firstWeight[in*(sf17L2+1)+out] = int8(weight)
		}
	}
	for _, field := range []any{&s.secondBias, &s.second, &s.lastBias, &s.last} {
		if err := binary.Read(r, binary.LittleEndian, field); err != nil {
			return err
		}
	}
	return nil
}
