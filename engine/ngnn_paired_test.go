package engine

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func pairedTestData(width int, stack bool) (EvalSpec, []byte) {
	spec := EvalSpec{
		Version: 1, Family: "sf17-layer-stack", Features: "relative-768",
		KingBuckets: 2, KingBucketMap: make([]uint8, 64), Widths: []int{width, 1},
		Activations: []string{"pairwise"}, Stacks: 8, StackRule: "ngn-piece-count",
		Quantization: []int{1, 254, 512, 6, 127, 16, 0}, Encoding: pairedEncoding, OutputScale: 0.25,
	}
	// A king on e1 mirrors to d1. An unmirrored lookup would choose bucket zero.
	spec.KingBucketMap[D1] = 1
	kind := uint32(pairedAffine)
	if stack {
		kind = pairedStack
		spec.Widths = []int{width, 16, 32, 1}
		spec.Activations = []string{"pairwise", "crelu", "crelu"}
	}
	var b bytes.Buffer
	b.WriteString("NGP1")
	for _, v := range []uint32{1, uint32(width), 2, kind} {
		b.Write(binary.LittleEndian.AppendUint32(nil, v))
	}
	b.Write(spec.KingBucketMap)
	rng := rand.New(rand.NewSource(1127))
	for i := 0; i < (2*768+1)*width; i++ {
		b.Write(binary.LittleEndian.AppendUint16(nil, uint16(int16(rng.Intn(513)-256))))
	}
	for bucket := 0; bucket < 8; bucket++ {
		for i, outputs := range spec.Widths[1:] {
			inputs := spec.Widths[i]
			for out := 0; out < outputs; out++ {
				b.Write(binary.LittleEndian.AppendUint32(nil, uint32(640+64*bucket)))
			}
			for out := 0; out < outputs; out++ {
				for in := 0; in < inputs; in++ {
					b.WriteByte(byte(int8(rng.Intn(256) - 128)))
				}
				b.Write(make([]byte, pairedStride(inputs)-inputs))
			}
		}
	}
	return spec, binary.LittleEndian.AppendUint32(b.Bytes(), crc32.ChecksumIEEE(b.Bytes()))
}

func pairedTestWrite(t *testing.T, path string, raw []byte) {
	t.Helper()
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func pairedTestJSON(t *testing.T, spec EvalSpec) []byte {
	t.Helper()
	type specAlias EvalSpec
	raw, err := json.Marshal(struct {
		specAlias
		Map []int `json:"king_bucket_map"`
	}{specAlias(spec), intsFromPairedMap(spec.KingBucketMap)})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func intsFromPairedMap(mapping []uint8) []int {
	out := make([]int, len(mapping))
	for i, v := range mapping {
		out[i] = int(v)
	}
	return out
}

func TestPairedKernelExact(t *testing.T) {
	rng := rand.New(rand.NewSource(1128))
	extremes := []int32{math.MinInt32, -1, 0, 1, 126, 127, 253, 254, 255, math.MaxInt32}
	for width := 16; width <= 2048; width += 16 {
		first, second := make([]int32, width/2), make([]int32, width/2)
		got, want := make([]byte, len(first)), make([]byte, len(first))
		for i := range first {
			first[i], second[i] = extremes[rng.Intn(len(extremes))], extremes[rng.Intn(len(extremes))]
		}
		pairedActivate(got, first, second)
		pairedActivateGo(want, first, second)
		if !bytes.Equal(got, want) {
			t.Fatalf("H%d pair mismatch: %v vs %v", width, got, want)
		}
		compactFirst, compactSecond := make([]int16, len(first)), make([]int16, len(second))
		for i := range first {
			compactFirst[i] = int16(min(math.MaxInt16, max(math.MinInt16, first[i])))
			compactSecond[i] = int16(min(math.MaxInt16, max(math.MinInt16, second[i])))
		}
		pairedActivateCompact(got, compactFirst, compactSecond)
		if !bytes.Equal(got, want) {
			t.Fatalf("H%d compact pair mismatch: %v vs %v", width, got, want)
		}
		stride := pairedStride(width)
		input, weight := make([]byte, stride), make([]int8, stride)
		for i := 0; i < width; i++ {
			input[i] = byte(rng.Intn(128))
			weight[i] = int8(rng.Intn(256) - 128)
		}
		input[0], input[1], weight[0], weight[1] = 127, 127, -128, -128
		if got, want := pairedDot(input, weight), pairedDotGo(input, weight); got != want {
			t.Fatalf("H%d dot = %d, want %d", width, got, want)
		}
	}
	t.Logf("all 128 allowed widths, paired AVX2 dispatch=%v", ngnn7HasAVX2)
}

func TestPairedRejectAndRetain(t *testing.T) {
	const width = 16
	spec, original := pairedTestData(width, true)
	dir := t.TempDir()
	valid, desc, bad := filepath.Join(dir, "valid.nnue"), filepath.Join(dir, "net.json"), filepath.Join(dir, "bad.nnue")
	pairedTestWrite(t, valid, original)
	pairedTestWrite(t, desc, pairedTestJSON(t, spec))
	s, err := loadEvalSpec(desc)
	if err != nil {
		t.Fatal(err)
	}
	net, err := s.loadWeights(valid)
	if err != nil || !net.ngn.valid() {
		t.Fatalf("valid paired net: %v", err)
	}

	packedBias := pairedHeaderSize + 2*(2*768+1)*width
	packedWeight := packedBias + 16*4
	layer2Bias := packedWeight + 16*32
	layer2Weight := layer2Bias + 32*4
	lastBias := layer2Weight + 32*32
	overflow := func(bias, weight int, positive bool) func([]byte) []byte {
		return func(data []byte) []byte {
			if positive {
				binary.LittleEndian.PutUint32(data[bias:], math.MaxInt32)
				data[weight] = 1
			} else {
				binary.LittleEndian.PutUint32(data[bias:], 1<<31)
				data[weight] = 255
			}
			return data
		}
	}
	flip := func(offset int, bits byte) func([]byte) []byte {
		return func(data []byte) []byte {
			data[offset] ^= bits
			return data
		}
	}
	cases := []struct {
		name, errorText string
		change          func([]byte) []byte
		fixCRC          bool
	}{
		{"magic", "magic or version", flip(0, 1), true},
		{"version", "magic or version", flip(4, 1), true},
		{"width", "header disagree", flip(8, 16), true},
		{"overflowing dimensions", "header disagree", func(data []byte) []byte {
			binary.LittleEndian.PutUint32(data[8:], math.MaxUint32)
			binary.LittleEndian.PutUint32(data[12:], math.MaxUint32)
			return data
		}, true},
		{"bucket count", "header disagree", flip(12, 1), true},
		{"other head", "header disagree", flip(16, 3), true},
		{"unknown head", "header disagree", flip(16, 32), true},
		{"out-of-range map", "header disagree", flip(20, 128), true},
		{"changed map", "header disagree", flip(20, 1), true},
		{"short header", "NGP1 header", func(data []byte) []byte { return data[:20] }, false},
		{"short payload", "weight length", func(data []byte) []byte { return data[:len(data)-1] }, false},
		{"trailing bytes", "weight length", func(data []byte) []byte { return append(data, 0) }, false},
		{"CRC", "CRC mismatch", flip(packedWeight, 1), false},
		{"first padding", "nonzero padding", flip(packedWeight+width, 1), true},
		{"second padding", "nonzero padding", flip(layer2Weight+16, 1), true},
		{"first overflow", "int32 affine overflow", overflow(packedBias, packedWeight, true), true},
		{"second underflow", "int32 affine overflow", overflow(layer2Bias, layer2Weight, false), true},
		{"output overflow", "int32 affine overflow", overflow(lastBias, lastBias+4, true), true},
		{"output underflow", "int32 affine overflow", overflow(lastBias, lastBias+4, false), true},
	}
	for _, embedded := range []bool{false, true} {
		u := NewUCIEngine()
		if err := u.searcher.ResizeHash(1); err != nil {
			t.Fatal(err)
		}
		fallback := EvaluatorBackendHCEName
		if embedded {
			if err := u.ConfigureEmbeddedNNUEStartup(); err != nil {
				t.Fatal(err)
			}
			fallback = u.searcher.SelectedEvaluatorBackend()
		}
		for _, tc := range cases {
			t.Run(tc.name+"/"+fallback, func(t *testing.T) {
				data := tc.change(bytes.Clone(original))
				if tc.fixCRC {
					end := len(data) - 4
					binary.LittleEndian.PutUint32(data[end:], crc32.ChecksumIEEE(data[:end]))
				}
				pairedTestWrite(t, bad, data)
				if reportEmbeddedNetSHA256 {
					if loaded, err := s.loadWeights(bad); loaded.ngn != nil || err == nil || !strings.Contains(err.Error(), tc.errorText) {
						t.Fatalf("expected %q, got %v", tc.errorText, err)
					}
					return
				}
				var out bytes.Buffer
				u.handleCommand("setoption name EvalSpec value "+desc, &out)
				u.handleCommand("setoption name EvalFile value "+valid, &out)
				u.handleCommand("setoption name UseNNUE value true", &out)
				if got := u.searcher.SelectedEvaluatorBackend(); got != EvaluatorBackendPairedName {
					t.Fatalf("load paired: %s: %s", got, &out)
				}
				active := u.evaluatorConfigSnapshot()
				out.Reset()
				u.handleCommand("setoption name EvalFile value "+bad, &out)
				if got := u.searcher.SelectedEvaluatorBackend(); got != EvaluatorBackendPairedName ||
					u.evaluatorConfigSnapshot() != active || !strings.Contains(out.String(), tc.errorText) {
					t.Fatalf("expected retained NGP1 and %q, got %s: %s", tc.errorText, got, &out)
				}
			})
		}
	}
	for _, tc := range []struct{ name, before, after string }{
		{"version", `"version":1`, `"version":2`},
		{"family", `"family":"sf17-layer-stack"`, `"family":"ngn-single"`},
		{"encoding", `"encoding":"ngn-paired-v1"`, `"encoding":"sf17-leb128"`},
		{"features", `"features":"relative-768"`, `"features":"halfkav2_hm"`},
		{"width zero", `"widths":[16,16,32,1]`, `"widths":[0,16,32,1]`},
		{"unaligned width", `"widths":[16,16,32,1]`, `"widths":[17,16,32,1]`},
		{"oversize width", `"widths":[16,16,32,1]`, `"widths":[2064,16,32,1]`},
		{"layer shape", `"widths":[16,16,32,1]`, `"widths":[16,15,32,1]`},
		{"activation", `"activations":["pairwise","crelu","crelu"]`, `"activations":["pairwise","screlu","crelu"]`},
		{"map ID", `"king_bucket_map":[0,0,0,`, `"king_bucket_map":[0,8,0,`},
		{"map null entry", `"king_bucket_map":[0,0,0,`, `"king_bucket_map":[0,null,0,`},
		{"map length", `"king_bucket_map":[0,0,0,`, `"king_bucket_map":[0,0,`},
		{"king bucket count", `"king_buckets":2`, `"king_buckets":3`},
		{"PSQT", `"psqt_buckets":0`, `"psqt_buckets":1`},
		{"PSQT missing", `"psqt_buckets":0,`, ``},
		{"stack count", `"stacks":8`, `"stacks":7`},
		{"stack rule", `"stack_rule":"ngn-piece-count"`, `"stack_rule":"sf17-piece-count"`},
		{"quantization", `"quantization":[1,254,512,6,127,16,0]`, `"quantization":[1,255,512,6,127,16,0]`},
		{"quantization null", `"quantization":[1,254,512,6,127,16,0]`, `"quantization":[1,254,512,6,127,16,null]`},
		{"output scale", `"output_scale":0.25`, `"output_scale":1`},
	} {
		t.Run("descriptor/"+tc.name, func(t *testing.T) {
			original := string(pairedTestJSON(t, spec))
			if !strings.Contains(original, tc.before) {
				t.Fatalf("invalid test mutation: %q", tc.before)
			}
			pairedTestWrite(t, desc, []byte(strings.Replace(original, tc.before, tc.after, 1)))
			if _, err := loadEvalSpec(desc); err == nil {
				t.Fatal("accepted invalid descriptor")
			}
			if !reportEmbeddedNetSHA256 {
				var out bytes.Buffer
				u := NewUCIEngine()
				if err := u.searcher.ResizeHash(1); err != nil {
					t.Fatal(err)
				}
				u.handleCommand("setoption name EvalSpec value "+desc, &out)
				u.handleCommand("setoption name EvalFile value "+valid, &out)
				u.handleCommand("setoption name UseNNUE value true", &out)
				if u.searcher.SelectedEvaluatorBackend() != EvaluatorBackendHCEName || !strings.Contains(out.String(), "error eval option") {
					t.Fatalf("invalid descriptor changed fallback: %s", &out)
				}
			}
		})
	}
}

func TestPairedRejectedEvalSpecClearsStagedDescriptor(t *testing.T) {
	if reportEmbeddedNetSHA256 {
		t.Skip("candidate builds do not expose EvalSpec")
	}
	spec, weights := pairedTestData(16, true)
	dir := t.TempDir()
	valid := filepath.Join(dir, "valid.json")
	invalid := filepath.Join(dir, "invalid.json")
	next := filepath.Join(dir, "replacement.nnue")
	raw := pairedTestJSON(t, spec)
	pairedTestWrite(t, valid, raw)
	pairedTestWrite(t, invalid, bytes.Replace(raw, []byte(`"quantization":`),
		[]byte(`"quantization":[1,254,512,6,127,16,0],"quantization":`), 1))
	pairedTestWrite(t, next, weights)

	u := NewUCIEngine()
	if err := u.ConfigureEmbeddedNNUEStartup(); err != nil {
		t.Fatal(err)
	}
	fallback := u.searcher.SelectedEvaluatorBackend()
	active := u.evaluatorConfigSnapshot().network
	var out bytes.Buffer
	u.handleCommand("setoption name EvalSpec value "+valid, &out)
	if u.evaluatorConfigSnapshot().spec == nil || out.Len() != 0 {
		t.Fatalf("valid paired descriptor did not stage: %s", &out)
	}
	u.handleCommand("setoption name EvalSpec value "+invalid, &out)
	if got := u.searcher.SelectedEvaluatorBackend(); got != fallback ||
		!strings.Contains(out.String(), `info string error eval option: EvalSpec: NGP1 descriptor: duplicate key "quantization"`) {
		t.Fatalf("expected descriptor rejection with evaluator %s, got %s: %s", fallback, got, &out)
	}
	out.Reset()
	u.handleCommand("setoption name EvalFile value "+next, &out)
	u.handleCommand("eval file", &out)
	if got := u.searcher.SelectedEvaluatorBackend(); got != fallback ||
		u.evaluatorConfigSnapshot().network != active ||
		!strings.Contains(out.String(), "matching EvalSpec descriptor required; keeping current evaluator") {
		t.Fatalf("rejected replacement changed %s (got %s): %s", fallback, got, &out)
	}
}

func pairedFixture(t *testing.T, width int, stack bool) *NGNN1Network {
	t.Helper()
	spec, data := pairedTestData(width, stack)
	path := filepath.Join(t.TempDir(), "incremental.nnue")
	pairedTestWrite(t, path, data)
	net, err := spec.loadWeights(path)
	if err != nil {
		t.Fatal(err)
	}
	return net.ngn
}

func pairedAssertRefresh(t *testing.T, e *workerEvaluator, pos *Position, fresh []int32) {
	t.Helper()
	n := e.nnue.network
	n.refresh(pos, fresh)
	if !slices.Equal(e.nnue.at(e.depth), fresh) {
		t.Fatalf("incremental accumulator diverged from refresh at ply %d", e.depth)
	}
	if got, want := e.nnue.evaluatePosition(e.depth, pos, n), n.evaluateBucket(fresh, pos.Turn(), n.bucket(pos)); got != want {
		t.Fatalf("incremental score %d, refreshed %d at ply %d", got, want, e.depth)
	}
}

func TestPairedSpecialMoves(t *testing.T) {
	for _, stack := range []bool{true, false} {
		n := pairedFixture(t, 48, stack)
		if !n.compactInput {
			t.Fatal("expected compact accumulation for bounded fixture")
		}
		testPairedSpecialMoves(t, n)
		// Exercise the same transitions with the full signed transformer range.
		for i := range n.weights {
			n.weights[i] = math.MaxInt16
			if i%2 == 0 {
				n.weights[i] = math.MinInt16
			}
		}
		n.compactInput = n.compactInputBound()
		if n.compactInput {
			t.Fatal("int16 overflow must select int32 accumulation")
		}
		testPairedSpecialMoves(t, n)
	}
}

func testPairedSpecialMoves(t *testing.T, n *NGNN1Network) {
	t.Helper()
	for _, tc := range []struct{ fen, move string }{
		{"r3k2r/pp6/8/8/8/8/PP6/R3K2R w KQkq - 0 1", "e1c1"},
		{"r3k2r/pp6/8/8/8/8/PP6/R3K2R b KQkq - 0 1", "e8g8"},
		{"4k3/8/8/3pP3/8/8/8/4K3 w - d6 0 1", "e5d6"},
		{"1r2k3/P7/8/8/8/8/8/4K3 w - - 0 1", "a7b8q"},
		{"8/4k3/8/8/8/8/4P3/4K3 w - - 0 1", "e1d1"},
	} {
		pos, err := ParseFEN(tc.fen)
		if err != nil {
			t.Fatal(err)
		}
		e := ngnn1NewWorker(t, n, pos)
		fresh := make([]int32, 2*n.hidden)
		pairedAssertRefresh(t, e, pos, fresh)
		found := false
		for _, move := range GenerateLegalMoves(pos) {
			if move.ToString() != tc.move {
				continue
			}
			found = true
			transition := e.mustPrepareMove(pos, move)
			ep, tag, clock, _ := pos.MakeMove(move)
			e.mustPushMadeMove(pos, transition, move, tag, ep, clock)
			pairedAssertRefresh(t, e, pos, fresh)
			e.mustPop()
			pos.UnMakeMove(move, tag, ep, clock)
			pairedAssertRefresh(t, e, pos, fresh)
		}
		if !found {
			t.Fatalf("missing legal move %s in %s", tc.move, tc.fen)
		}
		// The raw board rows stay fixed across a null move; the input order changes.
		transition := e.mustPrepareNull(pos)
		ep := pos.MakeNullMove()
		e.mustPushMadeNull(pos, transition, ep)
		pairedAssertRefresh(t, e, pos, fresh)
		e.mustPop()
		pos.UnMakeNullMove(ep)
		pairedAssertRefresh(t, e, pos, fresh)
	}
	if got := n.contextAt(E1, White); got.bucket != 1 || got.mirror != 7 {
		t.Fatalf("expected post-mirror asymmetric lookup, got %+v", got)
	}
}

func TestPairedIncrementalGames(t *testing.T) {
	dir := os.Getenv("NGN_PAIRED_TEST_FIXTURES")
	if dir == "" {
		t.Skip("set NGN_PAIRED_TEST_FIXTURES to run the 200-game parity check")
	}
	for _, name := range []string{"paired-stack", "paired-affine"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name+".nnue")
			spec, err := loadEvalSpec(path + ".json")
			if err != nil {
				t.Fatal(err)
			}
			net, err := spec.loadWeights(path)
			if err != nil {
				t.Fatal(err)
			}
			n := net.ngn
			fresh := make([]int32, 2*n.hidden)
			rng := rand.New(rand.NewSource(1128))
			e := ngnn1NewWorker(t, n, newUCIStartingPosition())
			type undo struct {
				move  Move
				ep    Square
				tag   PositionState
				clock uint8
			}
			var moves [100]undo
			completed, short, refreshes := 0, 0, 0
			for completed < 200 {
				pos := newUCIStartingPosition()
				if err := e.Reset(pos); err != nil {
					t.Fatal(err)
				}
				pairedAssertRefresh(t, e, pos, fresh)
				plies := 0
				for plies < len(moves) {
					legal := GenerateLegalMoves(pos)
					if len(legal) == 0 {
						break
					}
					move := legal[rng.Intn(len(legal))]
					transition := e.mustPrepareMove(pos, move)
					ep, tag, clock, _ := pos.MakeMove(move)
					moves[plies] = undo{move, ep, tag, clock}
					e.mustPushMadeMove(pos, transition, move, tag, ep, clock)
					if ngnn3PushedDelta(e, transition).refreshMask != 0 {
						refreshes++
					}
					pairedAssertRefresh(t, e, pos, fresh)
					plies++
				}
				for i := plies - 1; i >= 0; i-- {
					u := moves[i]
					e.mustPop()
					pos.UnMakeMove(u.move, u.tag, u.ep, u.clock)
					pairedAssertRefresh(t, e, pos, fresh)
				}
				if plies == len(moves) {
					completed++
				} else {
					short++
				}
			}
			if refreshes == 0 {
				t.Fatal("no king context transitions exercised")
			}
			t.Logf("%d complete 100-ply games plus %d terminal lines; %d king context transitions; compact=%v, row=%s, AVX2=%v",
				completed, short, refreshes, n.compactInput, ngnn1KernelBackend, ngnn7HasAVX2)
		})
	}
}
