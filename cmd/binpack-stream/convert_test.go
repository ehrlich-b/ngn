package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/ehrlich-b/ngn/trainer/binpack"
)

const fixture = "../../trainer/binpack/testdata/january-5243600-744067.binpack"

func TestConversion(t *testing.T) {
	c, err := newConverter("")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		raw   int16
		scale float64
		want  int16
		keep  bool
	}{
		{0, 1, 4, true},
		{2, 1, 8, true}, // 7.5 rounds away from zero
		{-8, 1, -5, true},
		{-5, 1, -4, true},
		{2, 2, 11, true},
		{26624, 1, 1415, true},
		{-26624, 1, -1432, true},
	} {
		if score, keep := c.score(test.raw, test.scale); score != test.want || keep != test.keep {
			t.Fatalf("score(%d, %g) = (%d, %v), want (%d, %v)",
				test.raw, test.scale, score, keep, test.want, test.keep)
		}
	}
	f, err := os.Open(fixture)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var kept, rejected int
	err = binpack.Decode(f, 0, func(e binpack.Entry) error {
		row, keep, err := c.convert(e, 1, 1, false)
		if err != nil {
			return err
		}
		if !keep {
			rejected++
			return nil
		}
		kept++
		expected, _ := c.score(e.Score, 1)
		if int16(binary.LittleEndian.Uint16(row[24:26])) != expected ||
			row[26] != byte(e.Result+1) || row[29] != 0 || row[30] != 0 || row[31] != 0 {
			t.Fatalf("invalid converted labels: %x", row[24:])
		}
		blocked := c
		blocked.conflicts = map[[32]byte]struct{}{k4Key(e.Position): {}}
		if _, keep, err := blocked.convert(e, 1, 1, false); keep || err != nil {
			t.Fatalf("conflict key did not reject the position: keep=%v error=%v", keep, err)
		}
		return nil
	})
	if err != nil || kept == 0 || rejected == 0 {
		t.Fatalf("fixture kept=%d rejected=%d error=%v", kept, rejected, err)
	}
}

func TestPostFactorEligibilityAndRounding(t *testing.T) {
	c, err := newConverter("")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(fixture)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	tested := false
	err = binpack.Decode(f, 0, func(e binpack.Entry) error {
		if tested {
			return nil
		}
		_, keep, err := c.convert(e, 1, 1, false)
		if err != nil || !keep {
			return err
		}
		tested = true
		e.Score = 2 // K4 maps to 7.5, rounds to 8, then 8 * 1.5 = 12.
		row, keep, err := c.convert(e, 1, 1.5, false)
		if err != nil || !keep || int16(binary.LittleEndian.Uint16(row[24:26])) != 12 {
			t.Fatalf("factor after K4 rounding: row=%x keep=%v error=%v", row, keep, err)
		}

		// The embedded K4 knots never reach the eligibility boundary.
		c.knots = [][2]float64{{-10001, -10001}, {10001, 10001}}
		for _, test := range []struct {
			raw    int16
			factor float64
			want   int16
			keep   bool
		}{
			{5, 1.1, 6, true},
			{-5, 1.1, -6, true},
			{10000, 1.1, 11000, true},
			{-10000, 1.1, -11000, true},
			{10001, 0.5, 0, false},
			{-10001, 0.5, 0, false},
			{10000, 4, 32767, true},
			{-10000, math.MaxFloat64, -32768, true},
		} {
			e.Score = test.raw
			row, keep, err := c.convert(e, 1, test.factor, false)
			got := int16(binary.LittleEndian.Uint16(row[24:26]))
			if err != nil || keep != test.keep || got != test.want {
				t.Fatalf("%+v: score=%d keep=%v error=%v", test, got, keep, err)
			}
		}
		return nil
	})
	if err != nil || !tested {
		t.Fatalf("quiet fixture tested=%v error=%v", tested, err)
	}
}

func TestPostFactorPerFile(t *testing.T) {
	data, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	second := filepath.Join(t.TempDir(), "second.binpack")
	if err := os.WriteFile(second, data, 0600); err != nil {
		t.Fatal(err)
	}
	stream := func(extra ...string) []byte {
		args := []string{"--workers", "2", "--tag-source-index", "--tag-new-sources", "--scale", fixture + "=1.010455762261643"}
		args = append(args, extra...)
		var out, report bytes.Buffer
		if err := run(append(args, fixture, second), &out, &report); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	base := stream()
	if len(base) == 0 || !bytes.Equal(base, stream("--post-factor", fixture+"=1", "--post-factor", second+"=1")) {
		t.Fatal("unit factors changed the stream")
	}
	changed := false
	want := bytes.Clone(base)
	for row := want; len(row) > 0; row = row[32:] {
		if binary.LittleEndian.Uint16(row[30:32]) == 1 {
			score := int16(binary.LittleEndian.Uint16(row[24:26]))
			binary.LittleEndian.PutUint16(row[24:26], uint16(2*score))
			changed = changed || score != 0
		}
	}
	if !changed || !bytes.Equal(want, stream("--post-factor", fixture+"=2")) {
		t.Fatal("expected only first-source scores to double")
	}
	for row := want; len(row) > 0; row = row[32:] {
		if binary.LittleEndian.Uint16(row[30:32]) == 2 {
			score := int16(binary.LittleEndian.Uint16(row[24:26]))
			binary.LittleEndian.PutUint16(row[24:26], uint16(3*score))
		}
	}
	if !bytes.Equal(want, stream("--post-factor", second+"=3", "--post-factor", fixture+"=2")) {
		t.Fatal("per-file factors depended on flag order")
	}
}

func TestPostFactorRepeatedInput(t *testing.T) {
	stream := func(extra ...string) []byte {
		t.Helper()
		var out, report bytes.Buffer
		if err := run(append(append([]string{"--workers", "2"}, extra...), fixture, fixture), &out, &report); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	base := stream()
	if len(base) == 0 || !bytes.Equal(base, stream("--post-factor", fixture+"=1")) {
		t.Fatal("a unit factor changed a stream that lists its file twice")
	}
	changed := false
	want := bytes.Clone(base)
	for row := want; len(row) > 0; row = row[32:] {
		score := int16(binary.LittleEndian.Uint16(row[24:26]))
		binary.LittleEndian.PutUint16(row[24:26], uint16(2*score))
		changed = changed || score != 0
	}
	if !changed || !bytes.Equal(want, stream("--post-factor", fixture+"=2")) {
		t.Fatal("expected the factor on every listing of the file")
	}
}

func TestPostFactorRefusals(t *testing.T) {
	reject := func(reason string, args ...string) {
		t.Helper()
		var out, report bytes.Buffer
		if err := run(args, &out, &report); err == nil || !strings.Contains(err.Error(), reason) || out.Len() != 0 {
			t.Fatalf("%v: want %q before output, got %v and %d bytes", args, reason, err, out.Len())
		}
	}
	for _, value := range []string{"0", "-1", "NaN", "+Inf", "-Inf", "1e400", "invalid"} {
		reject("finite and positive", "--post-factor", fixture+"="+value, fixture)
	}
	reject("FILE=VALUE", "--post-factor", fixture, fixture)
	reject("absent", "--post-factor", "unknown.binpack=1", fixture)
	reject("repeated", "--post-factor", fixture+"=1", "--post-factor", fixture+"=2", fixture)
	reject("--january-q", "--january-q", "--eligible-prefix", "16", "--post-factor", fixture+"=1", fixture)
}

func TestParallelOffsets(t *testing.T) {
	data, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "several-chunks.binpack")
	if err := os.WriteFile(path, bytes.Repeat(data, 4), 0600); err != nil {
		t.Fatal(err)
	}
	var output [2]bytes.Buffer
	for i, workers := range []string{"1", "2"} {
		if err := run([]string{"--workers", workers, "--seed", "23", "--keep", "0.7",
			"--shuffle-records", "32", path}, &output[i], &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
	}
	if output[0].Len() == 0 || !bytes.Equal(output[0].Bytes(), output[1].Bytes()) {
		t.Fatal("parallel chunks changed seeded byte order")
	}
}

func TestEligiblePrefix(t *testing.T) {
	var all, prefix, shuffled, report bytes.Buffer
	if err := run([]string{fixture}, &all, &report); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"--eligible-prefix", "64", fixture}, &prefix, &report); err != nil {
		t.Fatal(err)
	}
	if prefix.Len() != 64*32 || !bytes.Equal(prefix.Bytes(), all.Bytes()[:64*32]) {
		t.Fatal("eligible prefix did not preserve the first 64 converted rows")
	}

	if err := run([]string{"--eligible-prefix", "64", "--shuffle-records", "17", fixture},
		&shuffled, &report); err != nil {
		t.Fatal(err)
	}
	balance := make(map[string]int)
	for offset := 0; offset < prefix.Len(); offset += 32 {
		balance[string(prefix.Bytes()[offset:offset+32])]++
		balance[string(shuffled.Bytes()[offset:offset+32])]--
	}
	for _, count := range balance {
		if count != 0 {
			t.Fatal("shuffle changed prefix membership")
		}
	}
	if err := run([]string{"--eligible-prefix", "1000000000", fixture}, &bytes.Buffer{}, &report); err == nil {
		t.Fatal("short source accepted")
	}
}

func TestJanuaryPrefixTargets(t *testing.T) {
	f, err := os.Open(fixture)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c, err := newConverter("")
	if err != nil {
		t.Fatal(err)
	}
	var want []record
	_, err = binpack.DecodeJanuary(f, 0, func(e binpack.Entry, score int16) error {
		_, eligible, err := c.convert(e, 1, 1, false)
		if err != nil || !eligible {
			return err
		}
		row, err := binpack.JanuaryArchiveRecord(e, score)
		want = append(want, row)
		if len(want) == 1 {
			// Use a known January score on a quiet record to isolate conversion.
			e.Score = 593
			got, keep, err := c.convert(e, 1, 1, true)
			if err != nil || !keep || int16(binary.LittleEndian.Uint16(got[24:26])) != 25654 ||
				string(got[29:]) != "BTQ" {
				t.Fatalf("January score 593: row=%x keep=%v error=%v", got[24:], keep, err)
			}
			k4, keep, err := c.convert(e, 1.010455762261643, 1, false)
			if err != nil || !keep {
				t.Fatalf("K4 score 593: keep=%v error=%v", keep, err)
			}
			q := float64(binary.LittleEndian.Uint16(got[24:26]))/64000 + 0.5
			cp := int16(binary.LittleEndian.Uint16(k4[24:26]))
			k4Probability := 1 / (1 + math.Exp(-float64(cp)/400))
			if math.Round(q*1000) != 901 || cp != 361 || math.Round(k4Probability*1000) != 711 {
				t.Fatalf("raw 593: January Q %.6f, K4 %.6f (mapped score %d)", q, k4Probability, cp)
			}
			unitCP, _ := c.score(e.Score, 1)
			unitProbability := 1 / (1 + math.Exp(-float64(unitCP)/400))
			if unitCP != 359 || math.Round(unitProbability*1000) != 710 {
				t.Fatalf("raw 593: unit-scale K4 %.6f (mapped score %d)", unitProbability, unitCP)
			}
			t.Logf("raw 593: January Q %.3f, unit-scale K4 %.3f (%d cp), T76 K4 %.3f (%d cp)",
				q, unitProbability, unitCP, k4Probability, cp)
			e.Score = binpack.ProducerMaxScore + 1
			if _, keep, err := c.convert(e, 1, 1, true); keep || err == nil {
				t.Fatalf("out-of-range January score: keep=%v error=%v", keep, err)
			}
		}
		return err
	})
	const size = 16
	if err != nil || len(want) < size {
		t.Fatalf("fixture January rows=%d error=%v", len(want), err)
	}
	var output bytes.Buffer
	if err := run([]string{"--eligible-prefix", "16", "--january-q", fixture}, &output, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if output.Len() != 32*size {
		t.Fatalf("prefix bytes = %d", output.Len())
	}
	for i, row := range want[:size] {
		if !bytes.Equal(output.Bytes()[i*32:(i+1)*32], row[:]) {
			t.Fatalf("January row %d does not match the producer decoder", i)
		}
	}
	var control bytes.Buffer
	if err := run([]string{"--eligible-prefix", "16", fixture}, &control, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(control.Bytes(), output.Bytes()) {
		t.Fatal("generic calibration control produced January labels")
	}
}

func TestStreamProducerScoreGuard(t *testing.T) {
	c, err := newConverter("")
	if err != nil {
		t.Fatal(err)
	}
	for _, januaryQ := range []bool{false, true} {
		if _, keep, err := c.convert(binpack.Entry{Score: valueNone, Ply: 8}, 1, 1, januaryQ); keep || err != nil {
			t.Fatalf("VALUE_NONE with januaryQ=%v: keep=%v error=%v", januaryQ, keep, err)
		}
	}
	data, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	// Isolate the first stem without its continuations. Set low ply so
	// a corrupt score would go unnoticed if checked after the ply filter.
	data = data[:8+34]
	binary.LittleEndian.PutUint32(data[4:], 34)
	binary.BigEndian.PutUint16(data[8+28:], binary.BigEndian.Uint16(data[8+28:])&0xc000)
	binary.BigEndian.PutUint16(data[8+32:], 0)
	for _, test := range []struct {
		raw    int
		report string
		bad    bool
	}{
		{32002, `"value_none_skipped":1,"max_abs_raw":0`, false},
		{26624, `"value_none_skipped":0,"max_abs_raw":26624`, false},
		{-26624, `"value_none_skipped":0,"max_abs_raw":26624`, false},
		{26625, "raw score 26625", true},
		{-26625, "raw score -26625", true},
		{-32002, "raw score -32002", true},
		{-32768, "raw score -32768", true},
	} {
		encoded := 2 * test.raw
		if test.raw < 0 {
			encoded = -encoded - 1
		}
		binary.BigEndian.PutUint16(data[8+26:], uint16(encoded))
		path := filepath.Join(t.TempDir(), "score.binpack")
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		var output, report bytes.Buffer
		err := run([]string{path}, &output, &report)
		if test.bad {
			if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), test.report) {
				t.Fatalf("raw %d: got error %v", test.raw, err)
			}
		} else if err != nil || !strings.Contains(report.String(), test.report) {
			t.Fatalf("raw %d: report=%s error=%v", test.raw, &report, err)
		}
		if output.Len() != 0 {
			t.Fatalf("filtered raw %d was emitted", test.raw)
		}
	}
}

func TestValidateAndStreamLaterChunks(t *testing.T) {
	data, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	stem := func(raw uint16) []byte {
		tail := append([]byte(nil), data[:8+34]...)
		binary.LittleEndian.PutUint32(tail[4:], 34)
		binary.BigEndian.PutUint16(tail[8+26:], 2*raw)
		binary.BigEndian.PutUint16(tail[8+32:], 0)
		return tail
	}
	size := 8 + int(binary.LittleEndian.Uint32(data[4:]))
	payload := bytes.Repeat(data[8:size], 1024)
	firstChunk := append(append([]byte(nil), data[:8]...), payload...)
	binary.LittleEndian.PutUint32(firstChunk[4:], uint32(len(payload)))
	path := filepath.Join(t.TempDir(), "tail.binpack")
	contents := append(append(firstChunk, stem(binpack.ProducerMaxScore+1)...), stem(valueNone)...)
	if err := os.WriteFile(path, contents, 0600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	err = run([]string{"validate", path}, &output, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "26625") {
		t.Fatalf("validator got %v", err)
	}
	var summary validationEntry
	if err := json.Unmarshal(output.Bytes(), &summary); err != nil {
		t.Fatal(err)
	}
	var decoded uint64
	if err := binpack.Decode(bytes.NewReader(firstChunk), 0, func(binpack.Entry) error {
		decoded++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if summary.Valid || summary.Decoded != decoded+2 || summary.MaxAbsRaw != 26625 ||
		summary.ValueNoneSkipped == 0 || summary.SHA256 != fmt.Sprintf("%x", sha256.Sum256(contents)) {
		t.Fatalf("invalid manifest summary: %+v", summary)
	}
	t.Logf("validator: %+v", summary)

	// One worker completes the short prefix before fetching the invalid chunk.
	output.Reset()
	err = run([]string{"--workers", "1", "--eligible-prefix", "1", path}, &output, &bytes.Buffer{})
	if err != nil || output.Len() != 32 {
		t.Fatalf("bounded prefix: bytes=%d err=%v", output.Len(), err)
	}

	// Two workers may already have read the invalid chunk when stdout closes.
	writer := &brokenPipe{}
	err = run([]string{"--workers", "2", path}, writer, &bytes.Buffer{})
	if writer.writes == 0 || err == nil || !strings.Contains(err.Error(), path) ||
		!strings.Contains(err.Error(), "raw score 26625") {
		t.Fatalf("closed stream: writes=%d got %v", writer.writes, err)
	}
	t.Logf("closed stream rejected in-flight score: %v", err)
}

type brokenPipe struct {
	writes int
}

func (w *brokenPipe) Write([]byte) (int, error) {
	w.writes++
	return 0, syscall.EPIPE
}
