package engine

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"
	"unsafe"
)

func TestThreatLinesMatchLayout(t *testing.T) {
	layout, lines := threatRows(), threatLineTable()
	if uintptr(unsafe.Pointer(lines))%64 != 0 || unsafe.Sizeof(threatLine{}) != 64 {
		t.Fatal("lines are not cache lines")
	}
	rows := 0
	for view, color := range []Color{White, Black} {
		code := &threatCode[color]
		for _, attacker := range Pieces {
			for from := 0; from < 64; from++ {
				line := &lines[view][attacker][from]
				for to := 0; to < 64; to++ {
					for _, victim := range Pieces {
						want := int(layout[code[attacker]][from][to][code[victim]])
						reached := line.attacks&(1<<to) != 0 && (victim.Type() != Pawn || to >= 8 && to < 56)
						got, ok := line.row(victim, to)
						if !ok || !reached {
							got = -1
						}
						if got != want-1 {
							t.Fatalf("view %d attacker %d from %d victim %d to %d: row %d, want %d", view, attacker, from, victim, to, got, want-1)
						}
						if want != 0 {
							rows++
						}
					}
				}
			}
		}
	}
	if rows != 2*pp3wideThreatFeatures {
		t.Fatalf("rows=%d", rows)
	}
}

// randomThreatPosition places both kings and a random crowd, with no legality
// beyond what the move generator needs.
func randomThreatPosition(rng *rand.Rand) *Position {
	pos := newUCIStartingPosition()
	pos.Board = Bitboard{}
	squares := rng.Perm(64)
	place := func(piece Piece) {
		for i, sq := range squares {
			if piece.Type() != Pawn || sq >= 8 && sq < 56 {
				pos.Board.addPiece(Square(sq), piece)
				squares = append(squares[:i], squares[i+1:]...)
				return
			}
		}
	}
	place(WhiteKing)
	place(BlackKing)
	for i := rng.Intn(31); i > 0; i-- {
		piece := Pieces[rng.Intn(len(Pieces))]
		if piece.Type() != King {
			place(piece)
		}
	}
	return pos
}

func (r *pp3wideThreatRows) sorted(list []*int8) []int {
	base := uintptr(unsafe.Pointer(&r.table.weights[0]))
	var rows []int
	for _, ptr := range list {
		rows = append(rows, int(uintptr(unsafe.Pointer(ptr))-base)/r.table.width)
	}
	slices.Sort(rows)
	return rows
}

// The full lists of both boards, less the rows they share.
func threatRowsDiff(table *pp3wideThreatWeights, before, after *Bitboard, color Color, context ngnn3Context) (removed, added []int) {
	list := func(board *Bitboard) []int {
		r := &pp3wideThreatRows{table: table, width: table.width}
		r.refresh(board, color, context)
		return r.sorted(r.add[:r.added])
	}
	a, b := list(before), list(after)
	for _, row := range a {
		if _, shared := slices.BinarySearch(b, row); !shared {
			removed = append(removed, row)
		}
	}
	for _, row := range b {
		if _, shared := slices.BinarySearch(a, row); !shared {
			added = append(added, row)
		}
	}
	return removed, added
}

type threatDeltaCheck struct {
	pair    threatPairRows
	general threatPairRows
	moves   map[string]int
}

func newThreatDeltaCheck() *threatDeltaCheck {
	c := &threatDeltaCheck{moves: make(map[string]int)}
	table := newZeroThreatWeights(1)
	c.pair.init(table)
	c.general.init(table)
	return c
}

func (c *threatDeltaCheck) check(t *testing.T, before, after *Bitboard, move Move, mirrors [2]uint8) {
	t.Helper()
	changed := uint64(0)
	for sq := range before.mailbox {
		if before.mailbox[sq] != after.mailbox[sq] {
			changed |= 1 << sq
		}
	}
	contexts := [2]ngnn3Context{{mirror: mirrors[0]}, {mirror: mirrors[1]}}
	flips := [2]int{pp3wideThreatFlip(White, contexts[0]), pp3wideThreatFlip(Black, contexts[1])}
	for i := range c.pair.view {
		c.pair.view[i].reset()
		c.general.view[i].reset()
	}
	c.pair.delta(before, after, changed, move, &flips)
	c.general.deltaGo(before, after, changed, &flips)
	for i, color := range []Color{White, Black} {
		removed, added := threatRowsDiff(c.pair.view[i].table, before, after, color, contexts[i])
		for name, r := range map[string]*pp3wideThreatRows{"live": &c.pair.view[i], "plain Go": &c.general.view[i]} {
			gotRemoved, gotAdded := r.sorted(r.remove[:r.removed]), r.sorted(r.add[:r.added])
			if !slices.Equal(gotRemoved, removed) || !slices.Equal(gotAdded, added) {
				t.Fatalf("%s view %d move %v flips %v board %v\nremoved %v\nwant    %v\nadded %v\nwant  %v", name, i, move, flips, before.mailbox, gotRemoved, removed, gotAdded, added)
			}
		}
	}
	kind := "quiet"
	switch {
	case move.IsCastle():
		kind = "castle"
	case move.IsEnPassant():
		kind = "en passant"
	case move.PromoType() != NoType:
		kind = "promotion"
	case move.IsCapture():
		kind = "capture"
	}
	c.moves[kind]++
	c.moves["all"]++
}

func (c *threatDeltaCheck) checkMoves(t *testing.T, pos *Position, rng *rand.Rand) {
	t.Helper()
	var moves [256]Move
	n := GenerateMovesIntoBuffer(pos, moves[:])
	for _, move := range moves[:n] {
		if move.CapturedPiece() != NoPiece && move.CapturedPiece().Type() == King {
			continue
		}
		var next Position
		next.Board = pos.Board
		next.applyMoveBoard(move)
		bits := rng.Intn(4)
		c.check(t, &pos.Board, &next.Board, move, [2]uint8{uint8(bits&1) * 7, uint8(bits>>1) * 7})
	}
}

func checkThreatDeltas(t *testing.T) {
	c := newThreatDeltaCheck()
	rng := rand.New(rand.NewSource(1223))
	for i := 0; i < 1500; i++ {
		pos := randomThreatPosition(rng)
		pos.Side = []Color{White, Black}[i&1]
		c.checkMoves(t, pos, rng)
	}
	// Special moves, with lines through both squares an en passant empties.
	for _, fen := range []string{
		"r3k2r/1b2q1b1/8/8/8/8/1B2Q1B1/R3K2R w KQkq - 0 1",
		"r3k2r/1b2q1b1/8/8/8/8/1B2Q1B1/R3K2R b KQkq - 0 1",
		"4k3/8/8/r2pP2R/8/8/8/4K3 w - d6 0 1",
		"4k3/8/8/Q2Pp2q/8/8/8/4K3 w - e6 0 1",
		"3rk3/3n4/2b1b3/r2pP2R/3P4/3Q4/8/B3K2B w - d6 0 1",
		"3rk3/3n4/8/8/r2Pp2R/2N1N3/3R4/B3K2B b - d3 0 1",
		"n1n1k3/1P1P4/8/8/8/8/1p1p4/N1N1K3 w - - 0 1",
		"n1n1k3/1P1P4/8/8/8/8/1p1p4/N1N1K3 b - - 0 1",
	} {
		pos, err := ParseFEN(fen)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 8; i++ {
			c.checkMoves(t, pos, rng)
		}
	}
	for _, kind := range []string{"quiet", "capture", "promotion", "castle", "en passant"} {
		if c.moves[kind] == 0 {
			t.Fatalf("no %s move: %v", kind, c.moves)
		}
	}
	if c.moves["all"] < 10_000 {
		t.Fatalf("too few moves: %v", c.moves)
	}
	t.Log(fmt.Sprint(c.moves))
}

func TestThreatDeltaMatchesFullLists(t *testing.T) { checkThreatDeltas(t) }
