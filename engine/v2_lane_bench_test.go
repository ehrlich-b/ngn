package engine

import (
	"math/rand"
	"testing"
)

// Old and new forms of the search loop's parts over one fixed set of positions, for paired timing in one process.

type v2BenchCase struct {
	pos   *Position
	moves []Move
}

func v2BenchCases(b *testing.B) []v2BenchCase {
	var cases []v2BenchCase
	i := 0
	v2RandomWalk(b, rand.New(rand.NewSource(7)), 8000, func(pos *Position, _ Move) {
		if i++; i%16 != 0 {
			return
		}
		var buffer [256]Move
		n := GenerateMovesIntoBuffer(pos, buffer[:])
		pos.Hash()
		cases = append(cases, v2BenchCase{pos.Copy(), append([]Move(nil), buffer[:n]...)})
	})
	return cases
}

var v2BenchSink int

func benchmarkSEE(b *testing.B, see func(*Position, Move, int) bool) {
	cases := v2BenchCases(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, c := range cases {
			for _, m := range c.moves {
				if see(c.pos, m, -50) {
					v2BenchSink++
				}
			}
		}
	}
}

func BenchmarkV2SEENew(b *testing.B) { benchmarkSEE(b, seeGe) }
func BenchmarkV2SEEOld(b *testing.B) { benchmarkSEE(b, seeGeReference) }

func benchmarkQuiets(b *testing.B, fill func(*v2State, *v2Picker, *Position, int) int) {
	cases := v2BenchCases(b)
	s := new(v2State)
	rng := rand.New(rand.NewSource(8))
	tables := []*v2ContTable{v2RandomContTable(rng), v2RandomContTable(rng), v2RandomContTable(rng)}
	for k := 0; k < 3; k++ {
		s.fr(6 - []int{0, 1, 3}[k]).cont = tables[k]
	}
	var p v2Picker
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, c := range cases {
			s.pickerInit(&p, s.fr(6), EmptyMove)
			s.ensureThreats(&p, c.pos)
			n := fill(s, &p, c.pos, 6)
			v2BenchSink += n
		}
	}
}

func BenchmarkV2QuietsNew(b *testing.B) { benchmarkQuiets(b, (*v2State).genScoredQuiets) }
func BenchmarkV2QuietsOld(b *testing.B) { benchmarkQuiets(b, (*v2State).genQuietsGeneral) }

func benchmarkBest(b *testing.B, best func([]int32) int) {
	rng := rand.New(rand.NewSource(9))
	var lists [256][]int32
	for i := range lists {
		lists[i] = make([]int32, 1+rng.Intn(40))
		for j := range lists[i] {
			lists[i][j] = rng.Int31n(40000) - 20000
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, l := range lists {
			v2BenchSink += best(l)
		}
	}
}

func BenchmarkV2BestNew(b *testing.B) { benchmarkBest(b, v2BestScore) }
func BenchmarkV2BestGo(b *testing.B)  { benchmarkBest(b, v2BestScoreGo) }

// One node's work on a few moves: check test, make, legality, unmake.
func BenchmarkV2MakeNew(b *testing.B) {
	cases := v2BenchCases(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, c := range cases {
			var ci v2CheckInfo
			ci.set(c.pos)
			inCheck := c.pos.IsInCheck()
			for _, m := range c.moves[:min(len(c.moves), 6)] {
				if m.IsCastle() {
					continue
				}
				check := ci.givesCheck(&c.pos.Board, m)
				undo, _, ok := c.pos.makeV2Move(m, &ci, inCheck)
				if ok {
					c.pos.unmakeV2Move(m, undo)
				}
				if check {
					v2BenchSink++
				}
			}
		}
	}
}

func BenchmarkV2MakeOld(b *testing.B) {
	cases := v2BenchCases(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, c := range cases {
			for _, m := range c.moves[:min(len(c.moves), 6)] {
				if m.IsCastle() {
					continue
				}
				check := wave2GivesCheck(&c.pos.Board, m)
				ep, tag, clock, ok := c.pos.makeSearchMove(m)
				if ok {
					c.pos.UnMakeMove(m, tag, ep, clock)
				}
				if check {
					v2BenchSink++
				}
			}
		}
	}
}
