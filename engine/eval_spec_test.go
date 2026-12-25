package engine

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestEvalSpecOddWidthCReLU(t *testing.T) {
	// Use asymmetric king buckets and a nonzero first lane at an odd width.
	s := EvalSpec{Version: 1, Family: "ngn-single", Features: "relative-768",
		Widths: []int{3}, Activations: []string{"crelu"}, Stacks: 3,
		StackRule: "ngn-piece-count", Quantization: []int{8, 2}, OutputScale: 16,
		KingBuckets: 64, KingBucketMap: make([]uint8, 64), Encoding: "ngn-i16le"}
	s.KingBucketMap[B1] = 63
	s.KingBucketMap[H1] = 63
	if err := s.validateNGN(); err != nil {
		t.Fatal(err)
	}
	var weights bytes.Buffer
	rows := make([]byte, 2*ngnn1Features*s.KingBuckets*s.Widths[0])
	for _, square := range []Square{A1, B1} {
		row := 63*ngnn1Features + ngnn1Feature(WhiteKing, square, White)
		binary.LittleEndian.PutUint16(rows[2*row*s.Widths[0]:], 3)
	}
	weights.Write(rows)
	if err := binary.Write(&weights, binary.LittleEndian, []int16{
		2, 0, 0, // transformer bias
		3, 0, 0, -2, 0, 0, // first stack
		0, 0, 0, 0, 0, 0,
		0, 0, 0, 0, 0, 0,
	}); err != nil {
		t.Fatal(err)
	}
	weights.Write(make([]byte, 3*4))
	path := filepath.Join(t.TempDir(), "weights.i16")
	if err := os.WriteFile(path, weights.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	n, err := s.loadWeights(path)
	if err != nil || !n.ngn.valid() {
		t.Fatalf("load valid descriptor: %v", err)
	}
	state := ngnn1State{network: n.ngn}
	for _, tt := range []struct {
		fen  string
		want int
	}{
		{"4k3/8/8/8/8/8/8/K7 w - - 0 1", 2},
		{"4k3/8/8/8/8/8/8/1K6 w - - 0 1", 11},
		{"4k3/8/8/8/8/8/8/7K w - - 0 1", 11},
		{"7k/8/8/8/8/8/8/4K3 b - - 0 1", 11},
	} {
		pos, err := ParseFEN(tt.fen)
		if err != nil {
			t.Fatal(err)
		}
		state.reset(pos)
		if got := state.evaluatePosition(0, pos, n.ngn); got != tt.want {
			t.Errorf("%s: CReLU score %d, want %d", tt.fen, got, tt.want)
		}
	}
}

func TestW90EvalSpec(t *testing.T) {
	s, err := loadEvalSpec("evalspec/w90.json")
	if err != nil {
		t.Fatal(err)
	}
	if s.Widths[0] != 1024 || s.KingBuckets != 8 || s.Stacks != 8 {
		t.Fatalf("unexpected W90 descriptor: %+v", s)
	}
}

func TestEvalSpecRejectsShadowedQuantizationType(t *testing.T) {
	testEvalSpecRejectsShadowedType(t, "quantization", `"invalid"`, "string")
}

func TestEvalSpecRejectsShadowedKingMapType(t *testing.T) {
	testEvalSpecRejectsShadowedType(t, "king_bucket_map", `{}`, "object")
}

func testEvalSpecRejectsShadowedType(t *testing.T, field, value, jsonType string) {
	t.Helper()
	w90, err := os.ReadFile("evalspec/w90.json")
	if err != nil {
		t.Fatal(err)
	}
	affine, _ := pairedTestData(16, false)
	stack, _ := pairedTestData(16, true)
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"w90", w90},
		{"paired-affine", pairedTestJSON(t, affine)},
		{"paired-stack", pairedTestJSON(t, stack)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "spec.json")
			if err := os.WriteFile(path, tc.data, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := loadEvalSpec(path); err != nil {
				t.Fatalf("valid descriptor: %v", err)
			}
			object := bytes.TrimSpace(tc.data)
			invalid := `"` + field + `": ` + value
			for _, order := range []struct {
				name string
				data []byte
			}{
				{"wrong-type-first", append([]byte("{"+invalid+","), object[1:]...)},
				{"wrong-type-last", append(bytes.Clone(object[:len(object)-1]), ","+invalid+"}"...)},
			} {
				t.Run(order.name, func(t *testing.T) {
					if err := os.WriteFile(path, order.data, 0600); err != nil {
						t.Fatal(err)
					}
					var typeError *json.UnmarshalTypeError
					if _, err := loadEvalSpec(path); !errors.As(err, &typeError) || typeError.Value != jsonType {
						t.Fatalf("expected a %s type error, got %v", field, err)
					}
				})
			}
		})
	}
}

func TestEvalSpecDescriptorMutations(t *testing.T) {
	w90, err := os.ReadFile("evalspec/w90.json")
	if err != nil {
		t.Fatal(err)
	}
	affine, _ := pairedTestData(16, false)
	stack, _ := pairedTestData(16, true)
	for _, fixture := range []struct {
		name   string
		data   []byte
		legacy bool
	}{
		{"w90", w90, true},
		{"paired-affine", pairedTestJSON(t, affine), false},
		{"paired-stack", pairedTestJSON(t, stack), false},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "eval.json")
			pairedTestWrite(t, path, fixture.data)
			if _, err := loadEvalSpec(path); err != nil {
				t.Fatalf("valid descriptor: %v", err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(fixture.data, &fields); err != nil {
				t.Fatal(err)
			}
			check := func(name string, data []byte) {
				t.Run(name, func(t *testing.T) {
					pairedTestWrite(t, path, data)
					got, gotErr := loadEvalSpec(path)
					if !fixture.legacy {
						if gotErr == nil {
							t.Fatal("accepted malformed NGP1 descriptor")
						}
						return
					}
					// The aedf7c68 decoder binds fields directly to EvalSpec.
					var want EvalSpec
					decoder := json.NewDecoder(bytes.NewReader(data))
					decoder.DisallowUnknownFields()
					wantErr := decoder.Decode(&want)
					if wantErr == nil {
						if want.Version != 1 || want.Family != "ngn-single" {
							wantErr = fmt.Errorf("unsupported W90 version or family")
						} else {
							wantErr = want.validateNGN()
						}
					}
					if (wantErr == nil) != (gotErr == nil) {
						t.Fatalf("legacy error %v, got %v", wantErr, gotErr)
					}
					if wantErr == nil && !reflect.DeepEqual(got, want) {
						t.Fatalf("legacy descriptor %+v, got %+v", want, got)
					}
				})
			}
			object := bytes.TrimSpace(fixture.data)
			keys := make([]string, 0, len(fields))
			for field := range fields {
				keys = append(keys, field)
			}
			slices.Sort(keys)
			for _, field := range keys {
				value := fields[field]
				wrong := []byte(`"invalid"`)
				if value[0] == '"' {
					wrong = []byte("{}")
				}
				for _, bad := range []struct {
					name  string
					value []byte
				}{{"wrong-type", wrong}, {"null", []byte("null")}} {
					entry := fmt.Sprintf("%q:%s", field, bad.value)
					check(field+"/"+bad.name+"-first", []byte(fmt.Sprintf("{%s,%s", entry, object[1:])))
					check(field+"/"+bad.name+"-last", []byte(fmt.Sprintf("%s,%s}", object[:len(object)-1], entry)))
				}
				edited := maps.Clone(fields)
				delete(edited, field)
				check(field+"/missing", marshalEvalSpecMutation(t, edited))
				nullEntry := json.RawMessage(`[null]`)
				if value[0] == '[' {
					var items []json.RawMessage
					if err := json.Unmarshal(value, &items); err != nil {
						t.Fatal(err)
					}
					items[0] = json.RawMessage("null")
					nullEntry = marshalEvalSpecMutation(t, items)
				}
				edited[field] = nullEntry
				check(field+"/array-with-null", marshalEvalSpecMutation(t, edited))
				for _, bad := range []struct {
					name  string
					value string
				}{{"object", "{}"}, {"array", "[]"}, {"string", `"invalid"`}, {"boolean", "false"}, {"number", "0"}, {"null", "null"}} {
					if value[0] == bad.value[0] || (bad.name == "number" && value[0] >= '0' && value[0] <= '9') {
						continue
					}
					edited[field] = json.RawMessage(bad.value)
					check(field+"/"+bad.name, marshalEvalSpecMutation(t, edited))
				}
			}
		})
	}
}

func marshalEvalSpecMutation(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestPairedDescriptorObjectKeys(t *testing.T) {
	spec, _ := pairedTestData(16, true)
	valid := string(pairedTestJSON(t, spec))
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(valid), &fields); err != nil {
		t.Fatal(err)
	}
	ordered := marshalEvalSpecMutation(t, fields) // Marshal sorts keys.
	if got, err := decodePairedEvalSpec(ordered); err != nil || !reflect.DeepEqual(got, spec) {
		t.Fatalf("reordered descriptor: %+v, %v", got, err)
	}
	for _, tc := range []struct{ entry, want string }{
		{`"extra":[{"nested":{"bucket":0,"b\u0075cket":1}}]`, `duplicate key "bucket"`},
		{`"extra":[{"bucket":0},{"bucket":1}]`, `unknown field "extra"`},
		{`"PSQT_BUCKETS":0`, "unexpected key"},
	} {
		data := []byte(valid[:len(valid)-1] + "," + tc.entry + "}")
		if _, err := decodePairedEvalSpec(data); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", tc.entry, err, tc.want)
		}
	}
}

func TestEvalSpecRejectsTrailingData(t *testing.T) {
	valid, err := os.ReadFile("evalspec/w90.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, suffix, wantError string
	}{
		{"at byte limit", strings.Repeat(" ", evalSpecMaxBytes-len(valid)), ""},
		{"second object", "\n{}", "expected exactly one JSON object"},
		{"extra whitespace", strings.Repeat(" ", evalSpecMaxBytes+1-len(valid)), "descriptor exceeds"},
		{"second object beyond byte limit", strings.Repeat(" ", evalSpecMaxBytes+1) + "{}", "descriptor exceeds"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "spec.json")
			if err := os.WriteFile(path, []byte(string(valid)+tc.suffix), 0600); err != nil {
				t.Fatal(err)
			}
			_, err := loadEvalSpec(path)
			if tc.wantError == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("got %v, want %q", err, tc.wantError)
			}
		})
	}
}

func writeAsymmetricNativeEvalSpec(t *testing.T) (weightsPath, specPath string) {
	t.Helper()
	const width = 32
	data := ngnn3TestBytes(width, 2, 1, false)
	const mapOffset, weightOffset = 32, 96
	clear(data[mapOffset:])
	data[mapOffset+int(H1)] = 1
	// H1 uses bucket 0 and the A1 feature after native horizontal mirroring.
	// Bucket 1 stays zero so indexing the original king square changes the score.
	row := ngnn1Feature(WhiteKing, A1, White)
	binary.LittleEndian.PutUint16(data[weightOffset+2*width*row:], ngnn1QA)
	outputOffset := weightOffset + 2*width*(2*ngnn1Features+1)
	binary.LittleEndian.PutUint16(data[outputOffset:], 4)
	checksum := len(data) - 4
	binary.LittleEndian.PutUint32(data[checksum:], crc32.ChecksumIEEE(data[:checksum]))

	dir := t.TempDir()
	weightsPath = filepath.Join(dir, "asymmetric.nnue")
	if err := os.WriteFile(weightsPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	spec := EvalSpec{Version: 1, Family: "ngn-single", Features: "relative-768",
		KingBuckets: 2, KingBucketMap: data[mapOffset:weightOffset], Widths: []int{width},
		Activations: []string{"screlu"}, Stacks: 1, StackRule: "ngn-piece-count",
		Quantization: []int{ngnn1QA, ngnn1QB}, Encoding: "ngn-native", OutputScale: ngnn1Scale}
	encoded, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	specPath = filepath.Join(dir, "asymmetric.json")
	if err := os.WriteFile(specPath, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	return weightsPath, specPath
}

func TestEvalSpecNativeKingMapUCI(t *testing.T) {
	if reportEmbeddedNetSHA256 {
		t.Skip("candidate builds do not expose EvalSpec")
	}
	weights, spec := writeAsymmetricNativeEvalSpec(t)
	u := NewUCIEngine()
	var out bytes.Buffer
	u.handleCommand("position fen 4k3/8/8/8/8/8/8/7K w - - 0 1", &out)
	u.handleCommand("setoption name EvalFile value "+weights, &out)
	u.handleCommand("setoption name UseNNUE value true", &out)
	u.handleCommand("eval", &out)
	u.handleCommand("setoption name EvalSpec value "+spec, &out)
	u.handleCommand("eval", &out)
	u.handleCommand("setoption name EvalFile value "+weights, &out)
	u.handleCommand("eval", &out)
	u.handleCommand("setoption name EvalSpec value <empty>", &out)
	u.handleCommand("setoption name EvalFile value "+weights, &out)
	u.handleCommand("eval", &out)
	if got := out.String(); strings.Contains(got, "info string error") ||
		strings.Count(got, "eval backend ngnn3 score_cp 25 ") != 4 {
		t.Fatal(got)
	}
}

func TestEvalSpecStagesNextEvalFile(t *testing.T) {
	if reportEmbeddedNetSHA256 {
		t.Skip("candidate builds do not expose EvalSpec")
	}
	weights, spec := writeAsymmetricNativeEvalSpec(t)
	oldWeights := filepath.Join(t.TempDir(), "old.nnue")
	if err := os.WriteFile(oldWeights, ngnn1TestBytes(16, 17, false), 0600); err != nil {
		t.Fatal(err)
	}
	u := NewUCIEngine()
	if err := u.ConfigureEmbeddedNNUEStartup(); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	u.handleCommand("setoption name EvalFile value "+oldWeights, &out)
	old := u.evaluatorConfigSnapshot().network
	u.handleCommand("setoption name EvalSpec value "+spec, &out)
	u.handleCommand("isready", &out)
	if old == nil || u.evaluatorConfigSnapshot().network != old || u.searcher.SelectedEvaluatorBackend() != "ngnn1" {
		t.Fatalf("staging EvalSpec replaced the loaded weights: %s", &out)
	}
	u.handleCommand("setoption name EvalFile value "+weights, &out)
	u.handleCommand("isready", &out)
	if u.searcher.SelectedEvaluatorBackend() != "ngnn3" || strings.Contains(out.String(), "info string error") ||
		strings.Count(out.String(), "readyok\n") != 2 {
		t.Fatal(out.String())
	}
}

func TestRejectedEvalSpecKeepsLegacyDescriptor(t *testing.T) {
	if reportEmbeddedNetSHA256 {
		t.Skip("candidate builds do not expose EvalSpec")
	}
	for _, fixture := range []struct {
		name, descriptor, weights, wantError, wantEval string
	}{
		{"i16le reload", "", "", "", "eval backend ngnn1 score_cp 42 "},
		{"W90 width check", "evalspec/w90.json", "nets/ngn-h768-b8ba4c8d.nnue",
			"descriptor and ngn-native weight header disagree; keeping current evaluator", ""},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			dir := t.TempDir()
			descriptor, weights := fixture.descriptor, fixture.weights
			if descriptor == "" {
				descriptor = filepath.Join(dir, "legacy.json")
				weights = filepath.Join(dir, "legacy.i16")
				if err := os.WriteFile(descriptor, []byte(`{
					"version":1,"family":"ngn-single","features":"relative-768",
					"widths":[1],"activations":["crelu"],"stacks":1,
					"stack_rule":"ngn-piece-count","quantization":[8,2],
					"encoding":"ngn-i16le","output_scale":16
				}`), 0600); err != nil {
					t.Fatal(err)
				}
				// One lane, two output rows, and a bias of 42 score units.
				data := make([]byte, 2*(ngnn1Features+1+2)+4)
				binary.LittleEndian.PutUint32(data[len(data)-4:], 42)
				if err := os.WriteFile(weights, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			malformed := filepath.Join(dir, "malformed.json")
			if err := os.WriteFile(malformed, []byte(`{"quantization":"invalid"}`), 0600); err != nil {
				t.Fatal(err)
			}

			u := NewUCIEngine()
			if err := u.ConfigureEmbeddedNNUEStartup(); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			u.handleCommand("position startpos", &out)
			u.handleCommand("eval", &out)
			embedded := out.String()
			out.Reset()
			u.handleCommand("setoption name EvalSpec value "+descriptor, &out)
			if fixture.wantError == "" {
				u.handleCommand("setoption name EvalFile value "+weights, &out)
				u.handleCommand("eval", &out)
				if !strings.Contains(out.String(), fixture.wantEval) || strings.Contains(out.String(), "info string error") {
					t.Fatalf("initial legacy load: %s", &out)
				}
			} else if out.Len() != 0 {
				t.Fatalf("staging W90: %s", &out)
			}
			out.Reset()
			u.handleCommand("setoption name EvalSpec value "+malformed, &out)
			if !strings.Contains(out.String(), "info string error eval option: EvalSpec:") {
				t.Fatalf("expected descriptor rejection: %s", &out)
			}
			out.Reset()
			u.handleCommand("setoption name EvalFile value "+weights, &out)
			u.handleCommand("eval", &out)
			if fixture.wantError != "" {
				if !strings.Contains(out.String(), fixture.wantError) || !strings.HasSuffix(out.String(), embedded) {
					t.Fatalf("expected W90 width rejection and embedded retention: %s", &out)
				}
			} else if strings.Contains(out.String(), "info string error") || !strings.Contains(out.String(), fixture.wantEval) {
				t.Fatalf("expected legacy reload at 42 cp: %s", &out)
			}
		})
	}
}
