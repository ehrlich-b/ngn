package engine

import (
	"bufio"
	"math"
	"os"
	"testing"
)

// visitCaptureTestPositions walks the book roots and their immediate legal
// capture children. Tactical fixtures also cover rare move types.
func visitCaptureTestPositions(t *testing.T, visit func(*Position)) {
	t.Helper()
	book, err := os.Open("testdata/see-capture-openings.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()

	positions, children := 0, 0
	walk := func(pos *Position) {
		positions++
		visit(pos)
		for _, move := range GenerateLegalMoves(pos) {
			if !move.IsCapture() {
				continue
			}
			ep, tag, clock, _ := pos.MakeMove(move)
			visit(pos)
			children++
			pos.UnMakeMove(move, tag, ep, clock)
		}
	}
	scanner := bufio.NewScanner(book)
	for scanner.Scan() {
		pos := newUCIStartingPosition()
		playPVHistory(t, pos, scanner.Text())
		walk(pos)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if positions < 1000 {
		t.Fatalf("only %d book positions", positions)
	}
	t.Logf("%d book positions and %d legal capture children", positions, children)

	for _, fen := range []string{
		"r3k2r/8/8/3pP3/8/8/8/R3K2R w KQkq d6 0 1",
		"r1r1k3/1P6/8/8/8/8/6p1/4KR1R w - - 0 1",
		"r1r1k3/1P6/8/8/8/8/6p1/4KR1R b - - 0 1",
	} {
		pos, err := ParseFEN(fen)
		if err != nil {
			t.Fatal(err)
		}
		walk(pos)
	}
}

func TestSEEThresholdMatchesExchange(t *testing.T) {
	moves := 0
	visitCaptureTestPositions(t, func(pos *Position) {
		for _, move := range GenerateLegalMoves(pos) {
			moves++
			exact := staticExchangeEvaluation(pos, move)
			for threshold := -1000; threshold <= 1800; threshold += 10 {
				checkSEEThreshold(t, pos, move, exact, threshold)
			}
			for _, threshold := range [...]int{exact, exact + 1, math.MinInt, math.MaxInt} {
				checkSEEThreshold(t, pos, move, exact, threshold)
			}
		}
	})
	t.Logf("%d legal moves checked at 285 thresholds each", moves)
}

func checkSEEThreshold(t *testing.T, pos *Position, move Move, exact, threshold int) {
	if got := seeGe(pos, move, threshold); got != (exact >= threshold) {
		t.Fatalf("seeGe(%s, %s, %d) = %t, exact SEE = %d", GenerateFEN(pos), move.ToString(), threshold, got, exact)
	}
}
