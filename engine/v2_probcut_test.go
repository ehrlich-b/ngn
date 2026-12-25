package engine

import (
	"bufio"
	"os"
	"strings"
	"testing"
)

// Exercise the same pseudo-legal captures as ProbCut, then check each
// position reached by a legal capture. The book extends the local fixtures
// when it is available to the test runner.
func TestV2ProbCutVictimBound(t *testing.T) {
	testV2ProbCutBounds(t, func(_ *Position, move Move) (int, bool) {
		return int(move.CapturedPiece().seeWeight()), move.PromoType() == NoType
	})
}

func testV2ProbCutBounds(t *testing.T, bound func(*Position, Move) (int, bool)) {
	t.Helper()
	reduction := 0
	if os.Getenv("NGN_TEST_PROBCUT_LOWER_BOUND") == "1" {
		reduction = int(WhitePawn.seeWeight())
	}

	positions, children, captures := 0, 0, 0
	check := func(pos *Position) {
		var moves [256]Move
		n := GenerateCapturesIntoBuffer(pos, moves[:])
		for _, move := range moves[:n] {
			limit, applies := bound(pos, move)
			if !applies {
				continue
			}
			captures++
			if see := staticExchangeEvaluation(pos, move); see > limit-reduction {
				t.Fatalf("%s: capture %s has SEE %d above bound %d", GenerateFEN(pos), move.ToString(), see, limit-reduction)
			}
		}
	}
	checkPosition := func(pos *Position) {
		positions++
		check(pos)
		for _, move := range GenerateLegalMoves(pos) {
			if !move.IsCapture() {
				continue
			}
			ep, tag, clock, _ := pos.MakeMove(move)
			children++
			check(pos)
			pos.UnMakeMove(move, tag, ep, clock)
		}
	}
	t.Cleanup(func() {
		t.Logf("checked %d root positions, %d legal capture children, %d captures", positions, children, captures)
	})

	for _, fen := range []string{
		"4k3/8/8/3pP3/8/8/8/4K3 w - d6 0 1",
		"1r2k3/P7/8/8/8/8/8/4K3 w - - 0 1",
		"4k3/8/8/8/8/8/p7/1R2K3 b - - 0 1",
		"4k3/8/8/8/8/6r1/7Q/4K3 w - - 0 1",
	} {
		pos, err := ParseFEN(fen)
		if err != nil {
			t.Fatal(err)
		}
		checkPosition(pos)
	}
	if path := os.Getenv("NGN_TEST_PROBCUT_BOOK"); path != "" {
		book, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer book.Close()
		lines := bufio.NewScanner(book)
		for i := 0; i < 1000; i++ {
			if !lines.Scan() {
				t.Fatalf("opening book ended at line %d: %v", i+1, lines.Err())
			}
			pos := newUCIStartingPosition()
			for _, notation := range strings.Fields(lines.Text()) {
				move, err := ParseUCIMove(pos, notation)
				if err != nil {
					t.Fatalf("opening book line %d: %v", i+1, err)
				}
				pos.MakeMove(move)
			}
			checkPosition(pos)
		}
	}
	if children == 0 || captures == 0 {
		t.Fatal("fixtures did not exercise captures and their legal children")
	}
}

func TestV2ProbCutBoardBound(t *testing.T) {
	testV2ProbCutBounds(t, func(pos *Position, _ Move) (int, bool) {
		return v2ProbCutCaptureBound(pos), true
	})
}

func TestV2ProbCutSkipsCaptureGenerationAboveBoardBound(t *testing.T) {
	for _, tc := range []struct {
		fen  string
		want int
	}{
		{"4k3/8/8/8/8/8/8/4K3 w - - 0 1", 0},
		{"4k3/8/8/3pP3/8/8/8/4K3 w - d6 0 1", int(BlackPawn.seeWeight())},
		{"1r2k3/P7/8/8/8/8/8/4K3 w - - 0 1", int(BlackRook.seeWeight() + WhiteQueen.seeWeight() - WhitePawn.seeWeight())},
		{"4k3/8/8/8/8/8/p7/1R2K3 b - - 0 1", int(WhiteRook.seeWeight() + BlackQueen.seeWeight() - BlackPawn.seeWeight())},
	} {
		pos, err := ParseFEN(tc.fen)
		if err != nil {
			t.Fatal(err)
		}
		if got := v2ProbCutCaptureBound(pos); got != tc.want {
			t.Fatalf("%s: got bound %d, want %d", tc.fen, got, tc.want)
		}
		// A nil picker makes any attempt to generate captures fail the test.
		f := v2Frame{staticEval: 200}
		if score, ok := (*v2State)(nil).probCut(pos, nil, &f, nil, 0, 5, 5, 0, f.staticEval+tc.want+1, false); ok || score != 0 {
			t.Fatalf("%s: got (%d, %t), want (0, false)", tc.fen, score, ok)
		}
	}
}
