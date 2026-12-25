package engine

import (
	"crypto/sha256"
	"encoding/binary"
	"math/bits"
	"slices"
	"testing"
)

type contactKey [6]byte

func contactPath(k contactKey) (uint64, bool) {
	a, b, s, d := int(k[1]), int(k[3]), int(k[4]), int(k[5])
	if a >= 5 || b >= 5 || s == d || (a == 0 && (b == 0 || s < 8 || s >= 56)) || (b == 0 && (d < 8 || d >= 56)) {
		return 0, false
	}
	x, y := d%8-s%8, d/8-s/8
	switch a {
	case 0:
		return 0, abs(x) == 1 && y == 1-2*int(k[0])
	case 1:
		return 0, x*x+y*y == 5
	}
	if !((a != 3 && abs(x) == abs(y)) || (a != 2 && x*y == 0)) {
		return 0, false
	}
	step := (d - s) / max(abs(x), abs(y))
	var path uint64
	for q := s + step; q != d; q += step {
		path |= 1 << q
	}
	return path, true
}

type contactAudit struct {
	direct map[contactKey]int
	ids    map[contactKey]int
	packed [pp3wideThreatFeatures]int
}

func auditContacts(t *testing.T) *contactAudit {
	audit := &contactAudit{direct: make(map[contactKey]int), ids: make(map[contactKey]int)}
	sizes := [6][6]int{{0, 84, 0, 84}, {284, 168, 336, 336, 336}, {448, 560, 280, 560}, {672, 896, 896, 448}, {1120, 1456, 1456, 1456, 728}}
	rows := threatRows()
	classes, rejected := 0, 0
	for a := 0; a < 12; a++ {
		for b := 0; b < 12; b++ {
			start := len(audit.ids)
			size := sizes[a%6][b%6]
			for s := 0; s < 64; s++ {
				for d := 0; d < 64; d++ {
					k := contactKey{byte(a / 6), byte(a % 6), byte(b / 6), byte(b % 6), byte(s), byte(d)}
					_, active := contactPath(k)
					if active {
						digest := sha256.Sum256(k[:])
						audit.direct[k] = int(binary.BigEndian.Uint16(digest[:2]))%63 - 31
					}
					want := 0
					if active && size != 0 && (a%6 != b%6 || s > d) {
						audit.ids[k] = len(audit.ids)
						want = len(audit.ids)
					} else {
						rejected++
					}
					if got := int(rows[a][s][d][b]); got != want {
						t.Fatalf("key %v stored=%d want=%d", k, got, want)
					}
				}
			}
			if len(audit.ids)-start != size {
				t.Fatalf("class %d/%d size", a, b)
			}
			if size != 0 {
				classes++
			}
		}
	}
	if classes != 80 || rejected != 539408 || len(audit.ids) != 50416 || len(audit.direct) != 63408 {
		t.Fatal(classes, rejected, len(audit.ids), len(audit.direct))
	}
	for k, value := range audit.direct {
		row, ok := audit.ids[k]
		if !ok {
			row, ok = audit.ids[contactKey{k[2], k[3], k[0], k[1], k[5], k[4]}]
			if !ok {
				t.Fatal(k)
			}
		}
		audit.packed[row] += value
		if abs(audit.packed[row]) > 62 {
			t.Fatal(k, row)
		}
	}
	t.Log("589824 slots, 539408 invalid, 50416 rows, 80 classes, 63408 directed")
	return audit
}

func TestT50416Slots(t *testing.T) { auditContacts(t) }

// Capture actual refresh row pointers before any coefficient arithmetic.
type contactCapture struct {
	state pp3wideThreatState
	index map[*int8]int
}

func newContactCapture() *contactCapture {
	c := &contactCapture{index: make(map[*int8]int)}
	table := newZeroThreatWeights(1)
	c.state.rows.table = table
	for i := range table.weights {
		c.index[&table.weights[i]] = i
	}
	return c
}

func (c *contactCapture) bags(pos *Position) [2][]int {
	var net NGNN1Network
	c.state.reset(&net, pos)
	var bags [2][]int
	for p, color := range []Color{White, Black} {
		r := c.state.refreshRows(0, color, net.kingContext(pos, color))
		for _, ptr := range r.add[:r.added] {
			id, ok := c.index[ptr]
			if !ok {
				panic("unknown T pointer")
			}
			bags[p] = append(bags[p], id)
		}
	}
	return bags
}

func TestT50416Bags(t *testing.T) {
	c := newContactCapture()
	for _, stm := range []string{"w", "b"} {
		var batch [][2][]int
		for _, field := range []string{"7k/8/8/8/8/1n6/P7/3K4", "8/8/8/8/8/1k6/P7/3K4", "7k/8/8/8/8/1n6/P7/4K3", "3k4/8/8/r7/8/8/R7/3K4", "3k4/8/8/8/8/1p6/P7/3K4"} {
			pos, err := ParseFEN(field + " " + stm + " - - 0 1")
			if err != nil {
				t.Fatal(err)
			}
			batch = append(batch, c.bags(pos))
		}
		var ids []int
		offsets := []int{0}
		for p := 0; p < 2; p++ {
			for _, pair := range batch {
				ids = append(ids, pair[p]...)
				offsets = append(offsets, len(ids))
			}
		}
		if !slices.Equal(ids, []int{168, 181, 34785, 25291, 25291, 34915}) || !slices.Equal(offsets, []int{0, 1, 1, 2, 3, 3, 4, 4, 5, 6, 6}) {
			t.Fatal(stm, ids, offsets)
		}
	}
}

func TestT50416Directed(t *testing.T) {
	audit, c := auditContacts(t), newContactCapture()
	check := func(pos *Position) [2][]int {
		b := &pos.Board
		occ := b.WhiteOccupancy() | b.BlackOccupancy()
		bags := c.bags(pos)
		for side, king := range []Piece{WhiteKing, BlackKing} {
			flip := side * 56
			if bits.TrailingZeros64(b.pieces[king])&4 != 0 {
				flip ^= 7
			}
			var expected []int
			total, got := 0, 0
			for src := occ; src != 0; src &= src - 1 {
				s := bits.TrailingZeros64(src)
				a := byte(b.mailbox[s] - 1)
				for dst := occ; dst != 0; dst &= dst - 1 {
					d := bits.TrailingZeros64(dst)
					v := byte(b.mailbox[d] - 1)
					k := contactKey{a/6 ^ byte(side), a % 6, v/6 ^ byte(side), v % 6, byte(s ^ flip), byte(d ^ flip)}
					raw := contactKey{a / 6, a % 6, v / 6, v % 6, byte(s), byte(d)}
					if path, ok := contactPath(raw); !ok || path&occ != 0 {
						continue
					}
					total += audit.direct[k]
					if id, ok := audit.ids[k]; ok {
						expected = append(expected, id)
					}
				}
			}
			for _, id := range bags[side] {
				got += audit.packed[id]
			}
			if !slices.Equal(expected, bags[side]) || got != total {
				t.Fatalf("board %v side %d rows %v/%v sum %d/%d", b.mailbox, side, bags[side], expected, got, total)
			}
			slices.Sort(bags[side])
		}
		return bags
	}
	for k := range audit.direct {
		path, _ := contactPath(k)
		free := ^(path | SquareMask[k[4]] | SquareMask[k[5]])
		var pos Position
		pos.Board.addPiece(Square(k[4]), Piece(1+k[0]*6+k[1]))
		pos.Board.addPiece(Square(k[5]), Piece(1+k[2]*6+k[3]))
		pos.Board.addPiece(Square(bits.TrailingZeros64(free)), WhiteKing)
		pos.Board.addPiece(Square(bits.TrailingZeros64(free&(free-1))), BlackKing)
		original := check(&pos)
		for _, flip := range []int{7, 56} {
			var other Position
			for s, p := range pos.Board.mailbox {
				if p == NoPiece {
					continue
				}
				if flip == 56 {
					p = Piece(1 + (int(p)-1+6)%12)
				}
				other.Board.addPiece(Square(s^flip), p)
			}
			bags := check(&other)
			for i := 0; i < 2; i++ {
				if !slices.Equal(original[i], bags[i^(flip/56)]) {
					t.Fatal(k, flip)
				}
			}
		}
		for ; path != 0; path &= path - 1 {
			var blocked Position
			blocked.Board = pos.Board
			blocked.Board.addPiece(Square(bits.TrailingZeros64(path)), BlackKnight)
			check(&blocked)
		}
	}
	for _, field := range []string{"8/8/1n6/8/8/k7/8/R2K4", "4k3/8/n7/8/8/q7/8/R2K4", "3k4/8/8/8/8/8/R6r/3K4", "4k3/8/8/8/8/8/R6r/4K3"} {
		pos, err := ParseFEN(field + " w - - 0 1")
		if err != nil {
			t.Fatal(err)
		}
		check(pos)
	}
}
