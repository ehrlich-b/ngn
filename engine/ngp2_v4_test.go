package engine

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const signedBoard = "7k/8/8/8/8/1n6/P7/3K4"

func t50416TestFile() []byte {
	const h = 64
	const off = 96 + 13777*2*h
	const linear = off + pp3wideThreatFeatures*h
	const stack = linear + 12288*8*4
	data := make([]byte, stack+8*(16*h+1256)+4)
	copy(data, "NGP2")
	for i, v := range []uint32{4, h, 16, 2, 8, 7, 0} {
		binary.LittleEndian.PutUint32(data[4+4*i:], v)
	}
	copy(data[32:], ngp2KB16[:])
	data[96], data[96+h] = 128, 254
	data[off+168*h], data[off+25291*h] = 126, 130
	binary.LittleEndian.PutUint32(data[linear+2312*32:], 0xfffffffd)
	data[stack+64], data[stack+64+4*15] = 64, 255
	second := stack + 64 + 16*h + 128
	data[second], data[second+16*32+4] = 64, 64
	third := second + 1024
	data[third], data[third+4], data[third+8], data[third+9] = 70, 65, 64, 192
	ngp2TestSeal(data)
	return data
}

func v4Dir(t *testing.T) string {
	t.Helper()
	path := os.Getenv("T50416_FIXTURES")
	if path == "" {
		t.Skip("set T50416_FIXTURES to run trainer interchange")
	}
	return path
}

func v4Worker(t *testing.T, n *NGNN1Network, forceWide bool) *workerEvaluator {
	t.Helper()
	var search SearchEngine
	if err := search.SelectNGNN1Evaluator(n); err != nil {
		t.Fatal(err)
	}
	e, err := search.evaluatorModel.newWorker(new(hceEvaluator))
	if err != nil {
		t.Fatal(err)
	}
	if e.nnue.threats == nil || e.nnue.threats.rows.table != n.fileThreats() {
		t.Fatal("missing file table")
	}
	if forceWide {
		e.nnue.threats.wide = true
	}
	if e.nnue.compactInput() != (n.compactInput && !forceWide) {
		t.Fatal("wrong dispatch")
	}
	return e
}

func TestT50416Selection(t *testing.T) {
	data := t50416TestFile()
	if fmt.Sprintf("%x", sha256.Sum256(data[32:96])) != "86c900cfb89064fb2ab00b4d893ec7938d339f9121b07b383befa263f66394ac" {
		t.Fatal("KB16")
	}
	path := filepath.Join(t.TempDir(), "net.nnue")
	install := func(b []byte) {
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	install(data)
	u := NewUCIEngine()
	cfg := u.evaluatorConfigSnapshot()
	if cfg.usePP3WideThreats {
		t.Fatal("must default off")
	}
	cfg.useNNUE = true
	var log bytes.Buffer
	u.loadEvaluatorConfig(cfg, path, &log)
	if !strings.Contains(log.String(), "PP3WideThreats") || u.evaluatorConfigSnapshot().network != nil {
		t.Fatal("accepted v4 when disabled", log.String())
	}
	cfg.usePP3WideThreats = true
	cfg.pp3wideThreats = zero512()
	log.Reset()
	u.loadEvaluatorConfig(cfg, path, &log)
	if !strings.Contains(log.String(), "side table") {
		t.Fatal("accepted stale side weights")
	}
	cfg.pp3wideThreats = nil
	log.Reset()
	u.loadEvaluatorConfig(cfg, path, &log)
	cfg = u.evaluatorConfigSnapshot()
	n := cfg.network
	if n == nil || n.fileThreats() == nil || !n.compactInput || cfg.fileSHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) {
		t.Fatal("load", log.String())
	}
	if err := u.searcher.ConfigureThreads(2); err != nil {
		t.Fatal(err)
	}
	verify := func(file *pp3wideThreatWeights, raw, production int) {
		pos, err := ParseFEN(signedBoard + " w - - 0 1")
		if err != nil {
			t.Fatal(err)
		}
		got, _, err := u.searcher.EvaluateSelected(pos)
		if err != nil || got != raw {
			t.Fatal("selected", got, raw, err)
		}
		model := u.searcher.worker.evaluator.model
		if model.identity.pp3wideThreats != file {
			t.Fatal("identity")
		}
		for _, worker := range u.searcher.configuredWorkers() {
			e, err := prepareWorkerEvaluator(worker, model, pos, model.identity.hceGeneration)
			if err != nil {
				t.Fatal(err)
			}
			if (file == nil) != (e.nnue.threats == nil) || file != nil && e.nnue.threats.rows.table != file {
				t.Fatal("stale worker")
			}
			if got := e.nnue.evaluateNGP2Position(0, pos, true); got != production {
				t.Fatal("production", got, production)
			}
		}
	}
	verify(n.fileThreats(), 0, -1)
	bad := cfg
	bad.usePP3WideThreats = false
	if u.commitThreatConfig(bad) == nil {
		t.Fatal("disabled T under active v4")
	}
	if u.searcher.selectNGNN1Evaluator(n, newZeroThreatWeights(64)) == nil {
		t.Fatal("accepted conflicting same-width table")
	}
	stale := u.searcher.evaluatorModel
	stale.identity.pp3wideThreats = nil
	if _, err := stale.newWorker(new(hceEvaluator)); err == nil {
		t.Fatal("unbound v4 worker")
	}
	stale.identity.pp3wideThreats = zero512()
	if _, err := stale.newWorker(new(hceEvaluator)); err == nil {
		t.Fatal("wrong width")
	}
	data[4] = 3
	ngp2TestSeal(data)
	install(data)
	u.loadEvaluatorConfig(cfg, path, &log)
	verify(n.fileThreats(), 0, -1)
	data[4] = 4
	off := 96 + 13777*2*64
	clear(data[off : off+pp3wideThreatFeatures*64])
	ngp2TestSeal(data)
	install(data)
	u.loadEvaluatorConfig(cfg, path, &log)
	zero := u.evaluatorConfigSnapshot().network.fileThreats()
	if zero == n.fileThreats() {
		t.Fatal("reload retained file identity")
	}
	verify(zero, -30, -34)
	data = append(data[:off:off], data[off+pp3wideThreatFeatures*64:]...)
	data[4] = 3
	ngp2TestSeal(data)
	install(data)
	u.loadEvaluatorConfig(u.evaluatorConfigSnapshot(), path, &log)
	verify(nil, -30, -34)
}

func TestT50416Wire(t *testing.T) {
	root := v4Dir(t)
	signed, err := os.ReadFile(filepath.Join(root, "signed.nnue"))
	if err != nil || !bytes.Equal(signed, t50416TestFile()) {
		t.Fatal("independent signed image", err)
	}
	for _, item := range []struct {
		name   string
		margin int32
		sum    int32
	}{{"signed", 32513, 254}, {"tight", 0, 32767}, {"wide", -1, 32768}} {
		n, err := LoadNGNN1(filepath.Join(root, item.name+".nnue"))
		if err != nil {
			t.Fatal(err)
		}
		if n.ngp2.compactMargin != item.margin || n.compactInput != (item.margin >= 0) {
			t.Fatal(item.name, n.ngp2.compactMargin)
		}
		for _, wide := range []bool{false, true} {
			e := v4Worker(t, n, wide)
			for side, stm := range []string{"w", "b"} {
				pos, err := ParseFEN(signedBoard + " " + stm + " - - 0 1")
				if err != nil {
					t.Fatal(err)
				}
				if err := e.Reset(pos); err != nil {
					t.Fatal(err)
				}
				if e.nnue.at(0)[0] != item.sum {
					t.Fatal(item.name, wide, e.nnue.at(0)[0])
				}
				if item.name == "signed" {
					if e.nnue.at(0)[64] != 2 || e.nnue.evaluateNGP2Position(0, pos, false) != side || e.nnue.evaluateNGP2Position(0, pos, true) != 2*side-1 {
						t.Fatal("signed", stm, wide)
					}
				}
			}
		}
	}
	bad, err := os.ReadDir(filepath.Join(root, "reject"))
	if err != nil || len(bad) != 23 {
		t.Fatal("reject count", len(bad), err)
	}
	for _, f := range bad {
		path := filepath.Join(root, "reject", f.Name())
		if _, err := LoadNGNN1(path); err == nil {
			t.Fatal("accepted", path)
		}
		if _, err := loadEvalFile(path, nil); err == nil {
			t.Fatal("EvalFile accepted", path)
		}
		t.Log("rejected", f.Name())
	}
}

func TestT50416ModularUpdate(t *testing.T) {
	var base, dst, plus, minus [128]int16
	for i := range base {
		base[i], plus[i], minus[i] = 32765, 40, -41
	}
	added := []*int16{&plus[0], &minus[0]}
	applyPP3WideThreat16(dst[:], base[:], nil, added, nil, nil, 128)
	for _, v := range dst {
		if v != 32764 {
			t.Fatal("saturated partial sum", v)
		}
	}
}

func TestT50416ZeroTrees(t *testing.T) {
	root := v4Dir(t)
	for _, width := range []string{"768", "512"} {
		var pair [2]*NGNN1Network
		for i, suffix := range []string{"-v3", "-zero"} {
			n, err := LoadNGNN1(filepath.Join(root, "h"+width+suffix+".nnue"))
			if err != nil || (n.fileThreats() == nil) != (i == 0) {
				t.Fatal(suffix, err)
			}
			pair[i] = n
		}
		moves := GenerateLegalMoves(newUCIStartingPosition())
		if len(moves) != 20 {
			t.Fatal("expected 20 first moves")
		}
		for index, move := range moves {
			start := newUCIStartingPosition()
			if _, _, _, ok := start.MakeMove(move); !ok {
				t.Fatal("illegal first move", move)
			}
			fen := GenerateFEN(start)
			var result [2]string
			for i, n := range pair {
				e := ngnn5SearchEngine(t, n)
				pos, err := ParseFEN(fen)
				if err != nil {
					t.Fatal(err)
				}
				info := e.SearchFixed(pos, 12, nil)
				if info.Stopped || info.Depth != 12 || info.Nodes == 0 {
					t.Fatal("incomplete depth 12", fen)
				}
				pv := e.ExtractPVFromTT(pos, info.BestMove, 12)
				result[i] = fmt.Sprint(info.Nodes, " ", info.BestScore, " ", info.BestMove.ToString(), " ", pv)
			}
			if result[0] != result[1] {
				t.Fatal(width, fen, result)
			}
			t.Log(width, index, result[0])
		}
	}
}

func TestT50416PriceIdentity(t *testing.T) {
	path := os.Getenv("PP3WIDE_THREAT_NET")
	if path == "" {
		t.Skip("set PP3WIDE_THREAT_NET to W best")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	w, err := ReadNGNN1(bytes.NewReader(data))
	if err != nil || !strings.HasPrefix(digest, "d8d779c5d313") || w.hidden != 2048 || !w.hasPP3Wide() || w.fileThreats() != nil || w.kingMap != ngp2KB16 || w.kingBuckets != 16 || w.ngp2.psqt == nil || !w.compactInput || binary.LittleEndian.Uint32(data[4:]) != 3 {
		t.Fatal("W identity", digest, err)
	}
	for _, head := range w.ngp2.heads {
		if len(head.l1Weight) != 2048*16 {
			t.Fatal("W stack")
		}
	}
	for _, h := range []int{768, 512} {
		n, table := narrowPP3Wide(w, h), patternedThreats(h)
		crop := n.ngp2
		file := newZeroThreatWeights(h)
		copy(file.weights, table.weights)
		if !slices.Equal(crop.psqt, w.ngp2.psqt) || n.kingMap != w.kingMap {
			t.Fatal("PSQT or KB drift")
		}
		checkHalves := func(label string, small, original []int16) {
			if len(small)*w.hidden != len(original)*h {
				t.Fatal(label, "shape")
			}
			for i, v := range small {
				j := (i/(h/2))*(w.hidden/2) + i%(h/2)
				if v != original[j] {
					t.Fatal(label, h, i, j)
				}
			}
		}
		checkHalves("bias", n.bias, w.bias)
		checkHalves("PS", n.weights, w.weights)
		checkHalves("PP", crop.pp3wide, w.ngp2.pp3wide)
		for i, head := range crop.heads {
			full := w.ngp2.heads[i]
			half := h * ngp2L1 / 2
			if len(head.l1Weight) != 2*half || head.l1Bias != full.l1Bias ||
				!slices.Equal(head.l1Weight[:half], full.l1Weight[:half]) ||
				!slices.Equal(head.l1Weight[half:], full.l1Weight[len(full.l1Weight)/2:][:half]) ||
				head.l2Bias != full.l2Bias || head.l2Weight != full.l2Weight ||
				head.outputWeight != full.outputWeight || head.outputBias != full.outputBias ||
				head.skipWeight != full.skipWeight || head.affine != nil {
				t.Fatal("stack crop", h, i)
			}
		}
		for j, b := range table.weights {
			if b != 1 && b != -1 {
				t.Fatal("pattern", j)
			}
		}
		hash := sha256.New()
		if err := binary.Write(hash, binary.LittleEndian, table.weights); err != nil {
			t.Fatal(err)
		}
		s := newPP3WideThreatState(n, table)
		if !n.compactInput || s.wide {
			t.Fatal("priced dispatch not compact")
		}
		crop.fileThreats = file
		proof := n.threatProof()
		if proof.margin < 0 {
			t.Fatal("new proof selects wide")
		}
		if fmt.Sprint(pp3wideThreatAVX2) != os.Getenv("PP3WIDE_THREAT_AVX2") || ngnn1KernelBackend != "avx2" || !ngnn7HasAVX2 {
			t.Fatal("wrong dispatch")
		}
		t.Logf("W=%s H=%d T=%x old_margin=%d v4_margin=%d AVX2=%t AVX512=%t", digest, h, hash.Sum(nil), crop.compactMargin, proof.margin, pp3wideThreatAVX2, ngnn16UseAVX512)
	}
}
