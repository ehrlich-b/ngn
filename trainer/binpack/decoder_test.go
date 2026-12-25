package binpack

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"github.com/ehrlich-b/ngn/engine"
	"os"
	"testing"
)

type expected struct {
	FEN, Move, After string
	Score            int16
	Result           int
	Ply              uint16
}
type fixture struct {
	Name, Hex string
	Entries   []expected
}

func fixtures(t *testing.T) []fixture {
	t.Helper()
	b, e := os.ReadFile("testdata/semantic.json")
	if e != nil {
		t.Fatal(e)
	}
	var f []fixture
	if e = json.Unmarshal(b, &f); e != nil {
		t.Fatal(e)
	}
	if len(f) < 16 {
		t.Fatal("need sixteen semantic fixtures")
	}
	return f
}

func TestSemanticFixtures(t *testing.T) {
	for _, f := range fixtures(t) {
		t.Run(f.Name, func(t *testing.T) {
			raw, e := hex.DecodeString(f.Hex)
			if e != nil {
				t.Fatal(e)
			}
			i := 0
			e = Decode(bytes.NewReader(raw), 0, func(entry Entry) error {
				if i >= len(f.Entries) {
					t.Fatal("too many entries")
				}
				want := f.Entries[i]
				i++
				if FEN(entry) != want.FEN || entry.Move.ToString() != want.Move || entry.Score != want.Score || entry.Result != want.Result || entry.Ply != want.Ply {
					t.Fatalf("decoded %s %s %d %d %d; want %+v", FEN(entry), entry.Move.ToString(), entry.Score, entry.Result, entry.Ply, want)
				}
				// Reconstruct independently from the literal FEN, select its legal move,
				// and compare the resulting full position with a second literal FEN.
				p, e := engine.ParseFEN(want.FEN)
				if e != nil {
					t.Fatal(e)
				}
				found := false
				for _, m := range engine.GenerateLegalMoves(p) {
					if m.ToString() == want.Move {
						if m != entry.Move {
							t.Fatal("packed move differs from reconstructed legal move")
						}
						found = true
						p.MakeMove(m)
						break
					}
				}
				if !found {
					t.Fatal("fixture move not legal")
				}
				if engine.GenerateFEN(p) != want.After {
					t.Fatalf("after %s want %s", engine.GenerateFEN(p), want.After)
				}
				q, err := QRecord(entry)
				if abs(int(want.Score)) > 32000 {
					if err == nil {
						t.Fatal("invalid q admitted")
					}
				} else {
					if err != nil {
						t.Fatal(err)
					}
					sign := 1
					result := want.Result + 1
					if entry.Position.Turn() == engine.Black {
						sign = -1
						result = 2 - result
					}
					if int(int16(binary.LittleEndian.Uint16(q[24:26]))) != int(want.Score)*sign || int(q[26]) != result || q[30]&8 != 0 {
						t.Fatal("White-relative q/result or endpoint flag mismatch")
					}
				}
				return nil
			})
			if e != nil {
				t.Fatal(e)
			}
			if i != len(f.Entries) {
				t.Fatal("entry count")
			}
		})
	}
}
func TestTruncatedAndMalformed(t *testing.T) {
	for _, f := range fixtures(t) {
		raw, _ := hex.DecodeString(f.Hex)
		for n := 1; n < len(raw); n++ {
			if e := Decode(bytes.NewReader(raw[:n]), 0, func(Entry) error { return nil }); e == nil {
				t.Fatalf("%s truncation %d accepted", f.Name, n)
			}
		}
	}
	for _, data := range [][]byte{[]byte("NOPE0000"), {'B', 'I', 'N', 'P', 255, 255, 255, 255}} {
		if Decode(bytes.NewReader(data), 0, func(Entry) error { return nil }) == nil {
			t.Fatal("bad header admitted")
		}
	}
	b := bitReader{data: []byte{255}}
	if _, e := b.choice(3); e == nil {
		t.Fatal("out of range alphabet")
	}
	b = bitReader{data: []byte{255, 255, 255}}
	if _, e := b.delta(); e == nil {
		t.Fatal("overlong VLE")
	}
}
func TestQPerspective(t *testing.T) {
	for score, want := range map[int16]float64{-32000: 0, -16000: .25, 0: .5, 16000: .75, 32000: 1} {
		p, e := Probability(score)
		if e != nil || p != want {
			t.Fatal(score, p, e)
		}
	}
	for _, score := range []int16{-32768, -32002, 32001, 32002, 32767} {
		if _, e := Probability(score); e == nil {
			t.Fatal("invalid target")
		}
	}
	// Black STM +16000 becomes White -16000, then the trainer's STM sign
	// recovers +16000 and p=.75. It cannot become sigmoid(16000/400).
	fs := fixtures(t)
	raw, _ := hex.DecodeString(fs[1].Hex)
	raw[34] = 0x7d
	raw[35] = 0 // score zigzag 32000 -> +16000
	e := Decode(bytes.NewReader(raw), 1, func(entry Entry) error {
		q, e := QRecord(entry)
		if e != nil {
			return e
		}
		white := int16(binary.LittleEndian.Uint16(q[24:26]))
		if white != -16000 {
			t.Fatal(white)
		}
		p, _ := Probability(-white)
		if p != .75 {
			t.Fatal(p)
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
}

func TestMissingMovetextAndMultiChunk(t *testing.T) {
	fs := fixtures(t)
	raw, _ := hex.DecodeString(fs[0].Hex)
	bad := append([]byte(nil), raw...)
	bad[len(bad)-1] = 1
	if Decode(bytes.NewReader(bad), 0, func(Entry) error { return nil }) == nil {
		t.Fatal("missing movetext accepted")
	}
	stream := append(append([]byte(nil), raw...), raw...)
	count := 0
	if e := Decode(bytes.NewReader(stream), 0, func(Entry) error { count++; return nil }); e != nil || count != 2 {
		t.Fatal(count, e)
	}
	count = 0
	if e := Decode(bytes.NewReader(stream), 1, func(Entry) error { count++; return nil }); e != nil || count != 1 {
		t.Fatal(count, e)
	}
}
