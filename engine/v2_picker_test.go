package engine

import (
	"math"
	"math/rand"
	"testing"
)

func TestV2BestScoreMatchesGo(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	var buf [256 + 16]int32
	const cases = 200000
	for c := 0; c < cases; c++ {
		n := 1 + c%256
		start := rng.Intn(16)
		if start+n > 256 {
			start = 0
		}
		for i := range buf {
			buf[i] = math.MaxInt32 // an over-read would pick a lane outside the list
		}
		s := buf[start : start+n]
		spread := []int32{2, 8, 1000, math.MaxInt32}[rng.Intn(4)]
		fill := int32(rng.Intn(5) - 2)
		for i := range s {
			switch kind := rng.Intn(20); {
			case c%97 == 0:
				s[i] = fill // all equal
			case c%89 == 0:
				s[i] = math.MinInt32
			case kind == 0:
				s[i] = math.MaxInt32
			case kind == 1:
				s[i] = math.MinInt32
			default:
				s[i] = rng.Int31n(spread) - spread/2
			}
		}
		if got, want := v2BestScore(s), v2BestScoreGo(s); got != want {
			t.Fatalf("n=%d: got %d, want %d, %v", n, got, want, s)
		}
	}
	t.Logf("%d random lists of 1 to 256 scores", cases)
}

// v2RandomWalk calls visit on positions met in random legal games from a few starts.
func v2RandomWalk(t testing.TB, rng *rand.Rand, count int, visit func(*Position, Move)) {
	starts := []string{
		"rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1",
		"r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1",
		"8/2p5/3p4/KP5r/1R3p1k/8/4P1P1/8 w - - 0 1",
		"r3k2r/Pppp1ppp/1b3nbN/nP6/BBP1P3/q4N2/Pp1P2PP/R2Q1RK1 w kq - 0 1",
		"n1n5/PPPk4/8/8/8/8/4Kppp/5N1N b - - 0 1",
		"4k3/8/8/2K2pP1/8/8/1q6/8 w - f6 0 1",
	}
	done := 0
	for game := 0; done < count; game++ {
		pos, err := ParseFEN(starts[game%len(starts)])
		if err != nil {
			t.Fatal(err)
		}
		previous := EmptyMove
		for ply := 0; ply < 200 && done < count && pos.HalfMoveClock < 100; ply++ {
			moves := GenerateLegalMoves(pos)
			if len(moves) == 0 {
				break
			}
			visit(pos, previous)
			done++
			previous = moves[rng.Intn(len(moves))]
			if _, _, _, ok := pos.MakeMove(previous); !ok {
				t.Fatal("legal move refused")
			}
		}
	}
}

func v2RandomHistory(rng *rand.Rand) int16 {
	switch rng.Intn(16) {
	case 0:
		return 16384
	case 1:
		return -16384
	case 2:
		return math.MaxInt16
	case 3:
		return math.MinInt16
	}
	return int16(rng.Intn(32769) - 16384)
}

func v2RandomContTable(rng *rand.Rand) *v2ContTable {
	table := new(v2ContTable)
	for i := range table {
		for j := range table[i] {
			table[i][j] = v2RandomHistory(rng)
		}
	}
	return table
}

func TestV2ScoredQuietsMatchLegacy(t *testing.T) {
	if !v2PlainQuietScoring() {
		t.Skip("the default ordering policy is not the plain one")
	}
	rng := rand.New(rand.NewSource(2))
	s := new(v2State)
	for stm := range s.hist.main {
		for from := range s.hist.main[stm] {
			for to := range s.hist.main[stm][from] {
				for k := range s.hist.main[stm][from][to] {
					s.hist.main[stm][from][to][k] = v2RandomHistory(rng)
				}
			}
		}
	}
	for b := range s.hist.pawn {
		for pc := range s.hist.pawn[b] {
			for to := range s.hist.pawn[b][pc] {
				s.hist.pawn[b][pc][to] = v2RandomHistory(rng)
			}
		}
	}
	tables := []*v2ContTable{nil}
	for i := 0; i < 8; i++ {
		tables = append(tables, v2RandomContTable(rng))
	}
	const ply = 6
	positions, moves, skipped := 0, 0, 0
	var got, want v2Picker
	v2RandomWalk(t, rng, 20000, func(pos *Position, _ Move) {
		for k := 1; k <= 4; k++ {
			s.fr(ply - k + 1).cont = tables[rng.Intn(len(tables))]
		}
		s.pickerInit(&got, s.fr(ply), EmptyMove)
		s.ensureThreats(&got, pos)
		all := generateQuietsIntoBuffer(pos, got.moves[:])
		if all > 0 {
			pick := func() Move { return got.moves[rng.Intn(all)] }
			if rng.Intn(2) == 0 {
				got.ttMove, got.ttYielded = pick(), rng.Intn(4) != 0
			}
			got.killer, got.counter = pick(), pick()
		}
		want = got
		got.n = s.genScoredQuiets(&got, pos, ply)
		want.n = s.genQuietsGeneral(&want, pos, ply)
		if got.n != want.n {
			t.Fatalf("position %d: %d moves, want %d", positions, got.n, want.n)
		}
		for i := 0; i < got.n; i++ {
			if got.moves[i] != want.moves[i] || got.scores[i] != want.scores[i] || got.hscore[i] != want.hscore[i] {
				t.Fatalf("position %d move %d: got %v %d %d, want %v %d %d", positions, i,
					got.moves[i], got.scores[i], got.hscore[i], want.moves[i], want.scores[i], want.hscore[i])
			}
		}
		positions++
		moves += got.n
		if got.ttYielded {
			skipped++
		}
	})
	t.Logf("%d positions, %d scored moves, %d with a yielded hash move", positions, moves, skipped)
}
