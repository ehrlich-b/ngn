package binpack

import (
	"bytes"
	"os"
	"testing"

	"github.com/ehrlich-b/ngn/engine"
)

func TestJanuaryEnPassantAlphabet(t *testing.T) {
	// One complete chain from January 2024 (ODbL 1.0), chunk 5243600,
	// payload offset 744067, wrapped in a standalone BINP chunk.
	raw, err := os.ReadFile("testdata/january-5243600-744067.binpack")
	if err != nil {
		t.Fatal(err)
	}
	stats, err := DecodeJanuary(bytes.NewReader(raw), 0, func(e Entry, _ int16) error {
		switch e.Index {
		case 83:
			// b2b4 gives check. c4c3 blocks it, but c4xb3 e.p. does not.
			if e.Position.EnPassant != engine.B3 || e.Position.HasLegalEnPassant() ||
				e.Move.ToString() != "c4c3" || e.Score != 593 {
				t.Fatalf("wrong reply after double push: %s %s %d", FEN(e), e.Move.ToString(), e.Score)
			}
		case 86:
			if e.Move.ToString() != "c1c2" || e.Score != -679 {
				t.Fatalf("wrong continuation 86: %s %d", e.Move.ToString(), e.Score)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := JanuaryStats{DecodedChains: 1, TotalChains: 1, TotalPositions: 95,
		Decoded: 95, Retained: 87, Sentinel: 8}
	if stats != want {
		t.Fatalf("January stats %+v, want %+v", stats, want)
	}
}
