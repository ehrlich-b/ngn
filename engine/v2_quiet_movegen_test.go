package engine

import (
	"slices"
	"testing"
)

func TestV2QuietMoveGeneratorOrder(t *testing.T) {
	// The five v2 smoke positions, followed by perft roots. Walk two legal
	// plies from every root so that both colors and their changing rights,
	// blockers, captures and promotions contribute to the comparison.
	roots := []string{
		StandardPerftTests[0].FEN,
		"r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1",
		"8/2p5/3p4/KP5r/1R3p1k/8/4P1P1/8 w - - 0 1",
		"r1bqkb1r/pppp1ppp/2n2n2/4p2Q/2B1P3/8/PPPP1PPP/RNB1K1NR w KQkq - 4 4",
		"r1bqkbnr/1ppp1ppp/p1n5/1B2p3/4P3/5N2/PPPP1PPP/RNBQK2R w KQkq - 0 4",
		StandardPerftTests[1].FEN,
		"rnbq1k1r/pp1Pbppp/2p5/8/2B5/8/PPP1NnPP/RNBQK2R w KQ - 1 8",
		"r4rk1/1pp1qppp/p1np1n2/2b1p1B1/2B1P1b1/P1NP1N2/1PP1QPPP/R4RK1 w - - 0 10",
	}
	seen := make(map[uint64]struct{})
	var visit func(*Position, int)
	visit = func(pos *Position, depth int) {
		seen[pos.Hash()] = struct{}{}
		var all, want, got [256]Move
		n := GenerateMovesIntoBuffer(pos, all[:])
		nQuiet := 0
		for _, move := range all[:n] {
			if v2Quiet(move) {
				want[nQuiet] = move
				nQuiet++
			}
		}
		count := generateQuietsIntoBuffer(pos, got[:])
		if !slices.Equal(got[:count], want[:nQuiet]) {
			t.Fatalf("quiet subset mismatch for %s: got %v, want %v", GenerateFEN(pos), got[:count], want[:nQuiet])
		}
		if depth == 0 {
			return
		}
		for _, move := range GenerateLegalMoves(pos) {
			ep, tag, clock, _ := pos.MakeMove(move)
			visit(pos, depth-1)
			pos.UnMakeMove(move, tag, ep, clock)
		}
	}
	for _, fen := range roots {
		pos, err := ParseFEN(fen)
		if err != nil {
			t.Fatal(err)
		}
		visit(pos, 2)
	}
	if len(seen) < 1000 {
		t.Fatalf("compared only %d distinct positions", len(seen))
	}
	t.Logf("compared quiet subsets on %d distinct positions", len(seen))
}
