package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestSampleQuiet(t *testing.T) {
	const pgn = `
[Event "ordinary capture and check"]
1.e4 d5 2. exd5 Qxd5 3. Bb5+ c6 1-0

[Event "en passant"]
[FEN "4k3/8/8/3pP3/8/8/8/4K3 w - d6 0 1"]
1. exd6 Kd7 1/2-1/2

[Event "duplicate opening"]
1. e4 0-1
`
	all, err := sampleQuiet(strings.NewReader(pgn), 4, 20261124)
	if err != nil {
		t.Fatal(err)
	}
	if all.Games != 3 || all.Eligible != 5 || all.Unique != 4 {
		t.Fatalf("wrong game or quiet counts: %+v", all)
	}
	want := map[string]bool{
		"rnbqkbnr/pppppppp/8/8/4P3/8/PPPP1PPP/RNBQKBNR b KQkq - 0 1":    true,
		"rnbqkbnr/ppp1pppp/8/3p4/4P3/8/PPPP1PPP/RNBQKBNR w KQkq - 0 1":  true,
		"rnb1kbnr/pp2pppp/2p5/1B1q4/8/8/PPPP1PPP/RNBQK1NR w KQkq - 0 1": true,
		"8/3k4/3P4/8/8/8/8/4K3 w - - 1 1":                               true,
	}
	for _, fen := range all.Positions {
		if !want[fen] {
			t.Errorf("unexpected or duplicate quiet FEN %q", fen)
		}
		delete(want, fen)
	}
	first, err := sampleQuiet(strings.NewReader(pgn), 2, 20261124)
	if err != nil {
		t.Fatal(err)
	}
	second, err := sampleQuiet(strings.NewReader(pgn), 2, 20261124)
	if err != nil || !reflect.DeepEqual(first, second) {
		t.Fatalf("seed did not reproduce sample: %+v %+v %v", first, second, err)
	}
	if _, err := sampleQuiet(strings.NewReader("1. e5 1-0"), 1, 1); err == nil {
		t.Fatal("accepted an illegal SAN token")
	}
}
