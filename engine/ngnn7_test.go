package engine

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const ngnn7Fixtures = "../testdata/ngnn7"

func TestNGNN7ExactParity(t *testing.T) {
	root := ngnn7Fixtures
	pairs := [][2]string{
		{filepath.Join(root, "random_h16_k8_b1.nnue"), filepath.Join(root, "random_h16_k8_b1_evals.json")},
		{filepath.Join(root, "random_h32_k8_b8.nnue"), filepath.Join(root, "random_h32_k8_b8_evals.json")},
	}
	if path := os.Getenv("NGNN7_SMOKE_NET"); path != "" {
		pairs = append(pairs, [2]string{path, os.Getenv("NGNN7_SMOKE_EVALS")})
	}
	backend := "generic"
	if ngnn7HasAVX2 {
		backend = "avx2"
	}
	for _, paths := range pairs {
		t.Run(filepath.Base(paths[0]), func(t *testing.T) {
			raw, err := os.ReadFile(paths[0])
			if err != nil {
				t.Fatal(err)
			}
			reference, err := os.ReadFile(paths[1])
			if err != nil {
				t.Fatal(err)
			}
			var fixture struct {
				Format string
				SHA256 string `json:"network_sha256"`
				Cases  []struct {
					FEN    string
					EvalCP int `json:"eval_cp"`
					Bucket int
				}
			}
			if err := json.Unmarshal(reference, &fixture); err != nil {
				t.Fatal(err)
			}
			if fixture.Format != "NGNN7" || fixture.SHA256 != fmt.Sprintf("%x", sha256.Sum256(raw)) || len(fixture.Cases) != 380 {
				t.Fatal("unexpected NGNN7 reference metadata")
			}
			n, err := ReadNGNN1(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			if !n.valid() || !n.compactInput {
				t.Fatal("expected a validated compact NGNN7 network")
			}
			var state ngnn1State
			state.network = n
			wide := make([]int32, 2*n.hidden)
			for i, c := range fixture.Cases {
				pos, err := ParseFEN(c.FEN)
				if err != nil {
					t.Fatalf("case %d: %v", i, err)
				}
				if b := n.bucket(pos); b != c.Bucket {
					t.Fatalf("case %d: bucket %d, want %d", i, b, c.Bucket)
				}
				state.reset(pos)
				if got := state.evaluatePosition(0, pos, n); got != c.EvalCP {
					t.Fatalf("case %d (%s): %s = %d, want %d", i, c.FEN, backend, got, c.EvalCP)
				}
				n.refresh(pos, wide)
				us, them := wide[:n.hidden], wide[n.hidden:]
				if pos.Turn() == Black {
					us, them = them, us
				}
				var inputs [2 * ngnn1MaxHidden]byte
				ngnn7ActivateGo(inputs[:n.hidden], us)
				ngnn7ActivateGo(inputs[n.hidden:2*n.hidden], them)
				if got := n.head7[c.Bucket].evaluateGo(inputs[:2*n.hidden]); got != c.EvalCP {
					t.Fatalf("case %d (%s): generic = %d, want %d", i, c.FEN, got, c.EvalCP)
				}
			}
			t.Logf("%d cases, compact %s and generic Go both match at 0 cp", len(fixture.Cases), backend)
		})
	}
}

func TestNGNN7Malformed(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(ngnn7Fixtures, "random_h16_k8_b1.nnue"))
	if err != nil {
		t.Fatal(err)
	}
	check := func(t *testing.T, data []byte, want string) {
		t.Helper()
		if n, err := ReadNGNN1(bytes.NewReader(data)); n != nil || err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("ReadNGNN1: network returned=%t, error=%v, want %q", n != nil, err, want)
		}
	}
	for _, c := range []struct {
		name   string
		offset int
		value  uint32
		want   string
	}{
		{"version", 4, 3, "invalid version"},
		{"width", 8, 17, "invalid hidden size"},
		{"king buckets", 12, 0, "invalid king/output bucket counts"},
		{"output buckets", 16, 3, "invalid king/output bucket counts"},
		{"quantization", 24, 64, "invalid quantization"},
		{"king map", 32, 8, "king bucket map"},
		{"L1 width", 96, 16, "head widths or shifts"},
		{"L2 width", 100, 16, "head widths or shifts"},
		{"input shift", 104, 8, "head widths or shifts"},
		{"head shift", 108, 6, "head widths or shifts"},
		{"L1 bias", 112 + (8*768+1)*16*2 + 8*32, 1<<23 + 1, "head bias out of range"},
		{"L2 bias", len(raw) - 8 - 32 - 32*4, 1 << 31, "head bias out of range"},
		{"output bias", len(raw) - 8, 1 << 31, "head bias out of range"},
	} {
		t.Run(c.name, func(t *testing.T) {
			data := bytes.Clone(raw)
			binary.LittleEndian.PutUint32(data[c.offset:], c.value)
			binary.LittleEndian.PutUint32(data[len(data)-4:], crc32.ChecksumIEEE(data[:len(data)-4]))
			check(t, data, c.want)
		})
	}
	check(t, raw[:111], "NGNN7 header")
	check(t, raw[:len(raw)-1], "NGNN7 payload")
	check(t, append(bytes.Clone(raw), 0), "trailing data")
	raw[len(raw)-5] ^= 1
	check(t, raw, "CRC mismatch")
}

func TestNGNN7EvalFile(t *testing.T) {
	u := NewUCIEngine()
	if err := u.ConfigureEmbeddedNNUEStartup(); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	net := filepath.Join(ngnn7Fixtures, "random_h16_k8_b1.nnue")
	u.handleCommand("setoption name EvalFile value "+net, &out)
	u.handleCommand("setoption name UseNNUE value true", &out)
	u.handleCommand("position fen 4k3/8/8/8/8/8/8/4K3 w - - 0 1", &out)
	u.handleCommand("eval", &out)
	if !strings.Contains(out.String(), "eval backend ngnn7 score_cp -409 ") {
		t.Fatal(out.String())
	}
	u.handleCommand("setoption name EvalFile value <embedded>", &out)
	if backend := u.searcher.SelectedEvaluatorBackend(); backend != "ngnn3" {
		t.Fatalf("backend after NGNN3 reload = %q; %s", backend, out.String())
	}
}

func TestNGNN7LongWalk(t *testing.T) {
	n, err := LoadNGNN1(filepath.Join(ngnn7Fixtures, "random_h32_k8_b8.nnue"))
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(1104))
	type undo struct {
		move  Move
		ep    Square
		tag   PositionState
		clock uint8
	}
	var refresh ngnn1State
	refresh.network = n
	positions := 0
	assertRefresh := func(e *workerEvaluator, pos *Position) {
		t.Helper()
		refresh.reset(pos)
		incremental := e.nnue.evaluatePosition(e.depth, pos, n)
		full := refresh.evaluatePosition(0, pos, n)
		if incremental != full || !slices.Equal(e.nnue.at(e.depth), refresh.at(0)) {
			t.Fatalf("at position %d, ply %d, FEN %s: incremental=%d refresh=%d", positions, e.depth, GenerateFEN(pos), incremental, full)
		}
	}
	for positions < 20000 {
		pos := newUCIStartingPosition()
		e := ngnn1NewWorker(t, n, pos)
		var history []undo
		for ply := 0; ply < 100 && positions < 20000; ply++ {
			moves := GenerateLegalMoves(pos)
			if len(moves) == 0 {
				break
			}
			move := moves[rng.Intn(len(moves))]
			tr := e.mustPrepareMove(pos, move)
			ep, tag, clock, _ := pos.MakeMove(move)
			e.mustPushMadeMove(pos, tr, move, tag, ep, clock)
			history = append(history, undo{move, ep, tag, clock})
			assertRefresh(e, pos)
			positions++
		}
		for i := len(history) - 1; i >= 0; i-- {
			u := history[i]
			e.mustPop()
			pos.UnMakeMove(u.move, u.tag, u.ep, u.clock)
			assertRefresh(e, pos)
		}
	}
	t.Logf("%d forward positions and %d unmakes match refresh exactly", positions, positions)
}
