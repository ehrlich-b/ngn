package engine

import (
	"math/rand"
	"testing"
)

type v2PositionFields struct {
	board Bitboard
	side  Color
	ep    Square
	tag   PositionState
	hash  uint64
	clock uint8
}

func v2Fields(p *Position) v2PositionFields {
	return v2PositionFields{p.Board, p.Side, p.EnPassant, p.Tag, p.hash, p.HalfMoveClock}
}

// Pins on ranks, files and diagonals, double pushes, en passant that uncovers a rank or a diagonal, castles that
// give check, promotions and discovered checks.
var v2SpecialFENs = []string{
	"8/8/8/K2pP2r/8/8/8/7k w - d6 0 1",
	"8/8/8/1k1pP2R/8/8/8/7K w - d6 0 1",
	"4k3/8/8/8/1b1pP3/8/5K2/8 b - e3 0 1",
	"4k3/4r3/8/8/8/4N3/8/4K3 w - - 0 1",
	"4k3/8/8/b7/8/2P5/3BP3/4K2r w - - 0 1",
	"5k2/8/8/8/8/8/8/4K2R w K - 0 1",
	"3k4/8/8/8/8/8/8/R3K3 w Q - 0 1",
	"r3k2r/8/8/8/8/8/8/R3K2R b KQkq - 0 1",
	"4k3/1P6/8/8/8/8/6p1/4K2R w K - 0 1",
	"1k6/8/8/8/8/1N6/8/1R4K1 w - - 0 1",
	"6k1/5p2/8/3B4/2P5/1Q6/6PP/6K1 w - - 0 1",
	"rnbq1bnr/pppPkppp/8/8/8/8/PPPP1PPP/RNBQKBNR w KQ - 1 5",
	"r3k2r/1P4P1/8/2pP4/8/8/1p4p1/R3K2R w KQkq c6 0 1",
}

func v2CheckPositions(t *testing.T, count int, visit func(*Position, Move)) {
	for _, fen := range v2SpecialFENs {
		pos, err := ParseFEN(fen)
		if err != nil {
			t.Fatal(fen, err)
		}
		if isInCheck(pos, pos.Turn().Other()) {
			t.Fatal("illegal test position", fen)
		}
		visit(pos, EmptyMove)
		for _, m := range GenerateLegalMoves(pos) {
			child := pos.Copy()
			child.MakeMove(m)
			visit(child, m)
		}
	}
	v2RandomWalk(t, rand.New(rand.NewSource(4)), count, visit)
}

func v2AllMoves(pos *Position, buffer []Move) []Move {
	n := GenerateMovesIntoBuffer(pos, buffer)
	out := buffer[:0]
	for _, m := range buffer[:n] {
		if m.IsCastle() && !isLegalCastle(pos, m) {
			continue
		}
		out = append(out, m)
	}
	return out
}

func TestV2CheckInfoMatchesMake(t *testing.T) {
	positions, moves, checks, illegal := 0, 0, 0, 0
	v2CheckPositions(t, 20000, func(pos *Position, _ Move) {
		var ci v2CheckInfo
		ci.set(pos)
		var buffer [256]Move
		mover := pos.Turn()
		for _, m := range v2AllMoves(pos, buffer[:]) {
			want := wave2GivesCheck(&pos.Board, m)
			if got := ci.givesCheck(&pos.Board, m); got != want {
				t.Fatalf("%v move %v: gives check %v, want %v", v2Fields(pos), m, got, want)
			}
			child := pos.Copy()
			_, _, _, legal := child.makeSearchMove(m)
			mine := pos.Copy()
			_, check, ok := mine.makeV2Move(m, &ci, pos.IsInCheck())
			if ok != legal {
				t.Fatalf("%v move %v: legal %v, want %v (mover %v)", v2Fields(pos), m, ok, legal, mover)
			}
			if !legal {
				illegal++
				continue
			}
			if check != child.IsInCheck() || check != want {
				t.Fatalf("%v move %v: check %v, made %v, predicted %v", v2Fields(pos), m, check, child.IsInCheck(), want)
			}
			if check {
				checks++
			}
			moves++
		}
		positions++
	})
	t.Logf("%d positions, %d legal and %d illegal moves, %d checks", positions, moves, illegal, checks)
}

func TestV2SearchMakeMatchesMakeMove(t *testing.T) {
	positions, moves := 0, 0
	v2CheckPositions(t, 20000, func(pos *Position, _ Move) {
		var ci v2CheckInfo
		ci.set(pos)
		var buffer [256]Move
		pos.Hash()
		for _, m := range v2AllMoves(pos, buffer[:]) {
			want, got := pos.Copy(), pos.Copy()
			_, _, _, legal := want.makeSearchMove(m)
			before := v2Fields(got)
			undo, _, ok := got.makeV2Move(m, &ci, got.IsInCheck())
			if ok != legal {
				t.Fatalf("%v move %v: legal %v, want %v", before, m, ok, legal)
			}
			if !ok {
				if v2Fields(got) != before {
					t.Fatalf("%v move %v: refused move changed the position", before, m)
				}
				continue
			}
			if v2Fields(got) != v2Fields(want) {
				t.Fatalf("%v move %v: got %v, want %v", before, m, v2Fields(got), v2Fields(want))
			}
			if got.hash != computePositionKey(got) {
				t.Fatalf("%v move %v: key %x, computed %x", before, m, got.hash, computePositionKey(got))
			}
			got.unmakeV2Move(m, undo)
			if v2Fields(got) != before || got.hash != computePositionKey(got) {
				t.Fatalf("%v move %v: unmake gave %v", before, m, v2Fields(got))
			}
			moves++
		}
		positions++
	})
	t.Logf("%d positions, %d made and unmade moves", positions, moves)
}
