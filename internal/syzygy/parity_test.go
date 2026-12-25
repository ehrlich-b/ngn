package syzygy

import (
	"bufio"
	"fmt"
	"math/bits"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func randomTablePosition(rng *rand.Rand, key materialKey, black, ep bool) Position {
	for {
		p := Position{BlackToMove: black}
		var used uint64
		var lastMove move
		if ep {
			// Construct a legal double push that creates an actual capture.
			color := p.turn()
			enemy := color ^ 8
			file := rng.Intn(8)
			adjacent := file ^ 1
			rank := 4 - (color >> 3)
			to := 8*rank + file
			from := to + 16 - 4*color
			p.Pieces[enemy+Pawn] = bit(from)
			p.Pieces[color+Pawn] = bit(8*rank + adjacent)
			used = bit(from) | bit(to) | bit((from+to)/2) | bit(8*rank+adjacent)
			lastMove = move{from: from, to: to, piece: enemy + Pawn}
			p.BlackToMove = !black
		}
		for code, n := range key {
			for i := int(n) - bits.OnesCount64(p.Pieces[code]); i > 0; i-- {
				for {
					sq := rng.Intn(64)
					if used&bit(sq) != 0 || (code&7 == Pawn && (sq < 8 || sq >= 56)) {
						continue
					}
					used |= bit(sq)
					p.Pieces[code] |= bit(sq)
					break
				}
			}
		}
		if p.inCheck(p.turn() ^ 8) {
			continue
		}
		if !ep {
			return p
		}
		child, legal := p.play(lastMove)
		if !legal || child.EnPassant == 0 {
			continue
		}
		var captures [64]move
		for _, m := range child.moves(captures[:0], true) {
			if m.ep {
				if _, legal := child.play(m); legal {
					return child
				}
			}
		}
	}
}

func TestFathomParity(t *testing.T) {
	dir, oracle := os.Getenv("SYZYGY_TEST_TABLES"), os.Getenv("SYZYGY_TEST_FATHOM")
	if dir == "" || oracle == "" {
		t.Skip("requires the Fathom oracle and complete 3–5-piece tables")
	}
	tables := Open(dir)
	defer tables.Close()
	if tables.Largest() != 5 {
		t.Fatalf("largest=%d", tables.Largest())
	}
	names, err := filepath.Glob(filepath.Join(dir, "*.rtbw"))
	if err != nil || len(names) != 145 {
		t.Fatalf("WDL signatures=%d, error=%v", len(names), err)
	}
	cmd := exec.Command(oracle, dir)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	reader := bufio.NewScanner(out)
	rng := rand.New(rand.NewSource(1210))
	var counts [6][2]int
	mismatches, enPassant := 0, 0
	const samples = 100000
	for i := 0; i < samples; i++ {
		name := filepath.Base(names[i%len(names)])
		key, size, ok := materialFromName(strings.TrimSuffix(name, ".rtbw"))
		if !ok {
			t.Fatalf("invalid signature %s", name)
		}
		if rng.Intn(2) != 0 {
			key = key.flip()
		}
		black := i%2 == 1 // Signatures repeat every 145 samples, so each sees both turns.
		ep := key[Pawn] != 0 && key[Pawn+8] != 0 && rng.Intn(4) == 0
		p := randomTablePosition(rng, key, black, ep)
		if p.EnPassant != 0 {
			enPassant++
		}
		counts[size][p.turn()>>3]++
		group := func(kind int) uint64 { return p.Pieces[kind] | p.Pieces[kind+8] }
		_, err := fmt.Fprintf(in, "%x %x %x %x %x %x %x %x %d %d\n",
			p.occupied(0), p.occupied(8), group(King), group(Queen), group(Rook), group(Bishop),
			group(Knight), group(Pawn), p.EnPassant, p.turn()>>3)
		if err != nil || !reader.Scan() {
			t.Fatalf("oracle stopped at position %d: %v %v", i, err, reader.Err())
		}
		var wantWDL, wantDTZ, statusWDL, statusDTZ int
		if _, err := fmt.Sscan(reader.Text(), &wantWDL, &wantDTZ, &statusWDL, &statusDTZ); err != nil {
			t.Fatalf("oracle rejected position %d (%s, %+v): %s", i, name, p, reader.Text())
		}
		gotWDL, okWDL := tables.WDL(p)
		gotDTZ, okDTZ := tables.DTZ(p)
		if !okWDL || !okDTZ || statusWDL == 0 || statusDTZ == 0 || gotWDL != wantWDL || gotDTZ != wantDTZ {
			mismatches++
			if mismatches <= 20 {
				t.Errorf("sample %d %s %+v: Go %d/%d (%t/%t), C %d/%d (%d/%d)",
					i, name, p, gotWDL, gotDTZ, okWDL, okDTZ, wantWDL, wantDTZ, statusWDL, statusDTZ)
			}
		}
	}
	in.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d positions across %d signatures, white/black turns by cardinality %v, %d legal en passant positions, %d mismatches", samples, len(names), counts[3:], enPassant, mismatches)
}
