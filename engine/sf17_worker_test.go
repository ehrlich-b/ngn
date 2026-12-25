//go:build ngn_diag_sfnet && !ngn_candidate

package engine

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSF17RejectSmallArchitecture(t *testing.T) {
	spec, err := loadEvalSpec("evalspec/sf17-big.json")
	if err != nil {
		t.Fatal(err)
	}
	spec.Widths[0] = 128
	if err := validateSF17Spec(spec); err == nil || !strings.Contains(err.Error(), "small net") {
		t.Fatalf("expected a small-net error, got %v", err)
	}
}

func TestSF17CustomL1Widths(t *testing.T) {
	spec, err := loadEvalSpec("evalspec/sf17-big.json")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "custom.json")
	for _, width := range []int{256, 8256} {
		spec.Widths[0] = width
		encoded, err := json.Marshal(spec)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, encoded, 0600); err != nil {
			t.Fatal(err)
		}
		if loaded, err := loadEvalSpec(path); err != nil || loaded.Widths[0] != width {
			t.Fatalf("custom L1 width %d rejected: %v", width, err)
		}
		words, row := make([]int16, width), make([]int16, width)
		row[width-1] = 17
		worker := (&sf17Network{width: width, weight: row, psqt: make([][sf17PSQT]int32, 1)}).newWorker()
		var psqt [sf17PSQT]int32
		worker.update(words, &psqt, 0, true)
		if words[width-1] != 17 {
			t.Fatalf("width %d: last accumulator lane was not added", width)
		}
		worker.update(words, &psqt, 0, false)
		if words[width-1] != 0 {
			t.Fatalf("width %d: last accumulator lane was not subtracted", width)
		}
	}
	spec.Widths[0] = math.MaxInt &^ 1
	if err := validateSF17Spec(spec); err == nil {
		t.Fatal("accepted a width that cannot fit in a compressed transformer block")
	}
}

func TestSF17DescriptionLength(t *testing.T) {
	spec, err := loadEvalSpec("evalspec/sf17-big.json")
	if err != nil {
		t.Fatal(err)
	}
	const width = 2
	spec.Widths[0] = width
	transformer, stack := sf17Hashes(width)

	// A minimal big-net architecture with zero parameters.
	payload := binary.LittleEndian.AppendUint32(nil, transformer)
	for _, count := range []int{width, width * sf17Features, sf17PSQT * sf17Features} {
		payload = append(payload, sf17BlockMagic...)
		payload = binary.LittleEndian.AppendUint32(payload, uint32(count))
		payload = append(payload, make([]byte, count)...)
	}
	const stackBytes = (sf17L2+1)*(4+sf17Alignment) + sf17L3*(4+sf17Alignment) + 4 + sf17L3
	for i := 0; i < sf17PSQT; i++ {
		payload = binary.LittleEndian.AppendUint32(payload, stack)
		payload = append(payload, make([]byte, stackBytes)...)
	}

	header := func(length uint32) []byte {
		data := binary.LittleEndian.AppendUint32(nil, sf17Version)
		data = binary.LittleEndian.AppendUint32(data, transformer^stack)
		return binary.LittleEndian.AppendUint32(data, length)
	}
	for _, length := range []uint32{0, 1<<20 + 1} {
		description := strings.Repeat("x", int(length))
		r := io.MultiReader(bytes.NewReader(header(length)), strings.NewReader(description), bytes.NewReader(payload))
		if _, err := readSF17Weights(bufio.NewReader(r), spec); err != nil {
			t.Fatalf("description with %d bytes: %v", length, err)
		}
	}

	truncated := bytes.NewReader(append(header(math.MaxUint32), 'x'))
	_, err = readSF17Weights(bufio.NewReader(truncated), spec)
	if !errors.Is(err, io.EOF) || !strings.Contains(err.Error(), "read network description") {
		t.Fatalf("expected truncated description error, got %v", err)
	}
}

func TestSF17Panel9EvalPost(t *testing.T) {
	w90, sf17 := os.Getenv("NGN_W90_TEST_NET"), os.Getenv("NGN_SF17_TEST_NET")
	if w90 == "" || sf17 == "" {
		t.Skip("set NGN_W90_TEST_NET and NGN_SF17_TEST_NET to the local diagnostic weights")
	}
	oldScale, oldBase, oldDivisor := W2MaterialScale, W2MaterialBase, W2MaterialDivisor
	t.Cleanup(func() {
		W2MaterialScale, W2MaterialBase, W2MaterialDivisor = oldScale, oldBase, oldDivisor
	})

	u := NewUCIEngine()
	var out bytes.Buffer
	u.handleCommand("position fen 4k3/8/8/8/8/8/4P3/4K3 w - - 0 1", &out)
	u.handleCommand("setoption name W2MaterialBase value 8060", &out)
	u.handleCommand("setoption name W2MaterialDivisor value 16120", &out)
	u.handleCommand("setoption name EvalScalePct value "+sf17DefaultScalePct, &out)
	type evalMode struct {
		materialScale int
		post          string
		score         int
	}
	for _, arm := range []struct {
		spec, file, backend string
		modes               []evalMode
	}{
		{"w90", w90, "ngnn3", []evalMode{{0, "raw", 144}, {1, "raw", 72}}},
		{"sf17-big", sf17, "sf17-big", []evalMode{{0, "raw", 307}, {1, "raw", 307}, {1, "sf17", 286}}},
	} {
		u.handleCommand("setoption name EvalSpec value evalspec/"+arm.spec+".json", &out)
		u.handleCommand("setoption name EvalFile value "+arm.file, &out)
		u.handleCommand("setoption name UseNNUE value true", &out)
		for _, mode := range arm.modes {
			u.handleCommand(fmt.Sprintf("setoption name W2MaterialScale value %d", mode.materialScale), &out)
			u.handleCommand("setoption name EvalPost value "+mode.post, &out)
			u.handleCommand("eval", &out)
			want := fmt.Sprintf("eval backend %s score_cp %d ", arm.backend, mode.score)
			if got := out.String(); !strings.Contains(got, want) || strings.Contains(got, "info string error") {
				t.Fatalf("%s W2MaterialScale=%d EvalPost=%s: want %q, got %q", arm.spec, mode.materialScale, mode.post, want, got)
			}
			out.Reset()
		}
	}
}

func TestSF17Incremental(t *testing.T) {
	path := os.Getenv("NGN_SF17_TEST_NET")
	if path == "" {
		t.Skip("set NGN_SF17_TEST_NET to a local Stockfish 17 big net")
	}
	spec, err := loadEvalSpec("evalspec/sf17-big.json")
	if err != nil {
		t.Fatal(err)
	}
	n, err := loadSF17Weights(spec, path)
	if err != nil {
		t.Fatal(err)
	}
	model := evaluatorModel{identity: evaluatorModelIdentity{
		backend: evaluatorBackendSF17, sf17: n, sf17Scale: n.scale(),
	}}
	worker, err := model.newWorker(&hceEvaluator{})
	if err != nil {
		t.Fatal(err)
	}
	ref := n.newWorker()
	ref.reserve(0)
	ref.pending[0].valid = true
	root := ref.frame(0)
	check := func(pos *Position, game, ply int) {
		t.Helper()
		clear(root.psqt[:])
		for p, side := range [...]Color{White, Black} {
			words := ref.perspective(root, p)
			copy(words, n.bias)
			context := n.context(int(bitScanForward(pos.Board.pieces[GetPiece(King, side)])), side)
			for sq, piece := range pos.Board.mailbox {
				if validPiece(piece) {
					row := sf17Feature(context, ngnn1Feature(piece, Square(sq), side))
					ref.update(words, &root.psqt[p], row, true)
				}
			}
		}
		frame := worker.sf17.materialize(worker.depth)
		if frame.psqt != root.psqt || !slices.Equal(frame.words, root.words) {
			t.Fatalf("game %d ply %d accumulator mismatch at %s", game, ply, GenerateFEN(pos))
		}
		p, v := worker.sf17.raw(worker.depth, pos)
		rp, rv := ref.raw(0, pos)
		if p != rp || v != rv || worker.SearchSTM(pos) != ref.evaluate(0, pos, n.scale(), false) {
			t.Fatalf("game %d ply %d eval mismatch at %s", game, ply, GenerateFEN(pos))
		}
	}
	type scenario struct{ fen, first string }
	starts := []scenario{
		{"rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1", ""},
		{"r3k2r/pp3ppp/8/8/8/8/PP3PPP/R3K2R w KQkq - 0 1", "e1g1"},
		{"r3k2r/pp3ppp/8/8/3pP3/8/PP3PPP/R3K2R b KQkq e3 0 1", "d4e3"},
		{"r3k2r/pp3ppp/8/8/8/8/PP3PPP/R3K2R b KQkq - 0 1", "e8c8"},
		{"r3k2r/1Pp2ppp/8/8/8/8/PP3PPP/R3K2R w KQkq - 0 1", "b7a8n"},
		{"r4rk1/pp3ppp/8/8/8/8/PP3PPP/R3K2R w - - 0 1", "e1d1"},
	}
	type undo struct {
		move Move
		ep   Square
		tag  PositionState
		rule uint8
	}
	rng := rand.New(rand.NewSource(20261127))
	var castles, ep, promotions, kingRefreshes, mirrors, shortGames int
	for game := 0; game < 200; {
		s := starts[game%len(starts)]
		pos, err := ParseFEN(s.fen)
		if err != nil {
			t.Fatal(err)
		}
		if err := worker.Reset(pos); err != nil {
			t.Fatal(err)
		}
		check(pos, game, 0)
		var history [100]undo
		plies := 0
		for ; plies < len(history); plies++ {
			moves := GenerateLegalMoves(pos)
			if len(moves) == 0 {
				break
			}
			move := moves[rng.Intn(len(moves))]
			if plies == 0 && s.first != "" {
				move = EmptyMove
				for _, legal := range moves {
					if legal.ToString() == s.first {
						move = legal
						break
					}
				}
				if move == EmptyMove {
					t.Fatalf("invalid fixture move %s at %s", s.first, s.fen)
				}
			}
			delta := worker.mustPrepareMove(pos, move)
			if move.IsCastle() {
				castles++
			}
			if move.IsEnPassant() {
				ep++
			}
			if move.PromoType() != NoType {
				promotions++
			}
			if delta.delta.refreshMask != 0 {
				kingRefreshes++
				p := 0
				if pos.Side == Black {
					p = 1
				}
				k := n.context(int(move.Source()), pos.Side)
				if k.mirror != delta.delta.contexts[p].mirror {
					mirrors++
				}
			}
			oldEP, oldTag, oldRule, legal := pos.MakeMove(move)
			if !legal {
				t.Fatal("legal move generator returned illegal move")
			}
			history[plies] = undo{move, oldEP, oldTag, oldRule}
			worker.mustPushMadeMove(pos, delta, move, oldTag, oldEP, oldRule)
			check(pos, game, plies+1)
		}
		for i := plies - 1; i >= 0; i-- {
			u := history[i]
			pos.UnMakeMove(u.move, u.tag, u.ep, u.rule)
			worker.mustPop()
			check(pos, game, i)
		}
		oldEP := pos.MakeNullMove()
		worker.mustPushMadeNull(pos, workerEvalNull{}, oldEP)
		check(pos, game, -1)
		pos.UnMakeNullMove(oldEP)
		worker.mustPop()
		check(pos, game, 0)
		if plies == len(history) {
			game++
		} else {
			shortGames++
		}
	}
	if castles == 0 || ep == 0 || promotions == 0 || kingRefreshes == 0 || mirrors == 0 {
		t.Fatal("insufficient special move coverage")
	}
	t.Logf("%s: 200 complete 100-ply games, %d short games; castling %d, en passant %d, promotion %d, king refresh %d, mirror %d",
		ngnn1KernelBackend, shortGames, castles, ep, promotions, kingRefreshes, mirrors)
}
