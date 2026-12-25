package engine

import "testing"

// When the clock runs out inside an iteration, a root move that already failed high in it is the best move known and
// must be played. The search used to go back to the previous iteration's move.
func TestV2PartialRootMoveIsPlayed(t *testing.T) {
	setOption(t, "V2_PartialRoot")
	changed := 0
	for _, fen := range []string{
		"2rr3k/pp3pp1/1nnqbN1p/3pN3/2pP4/2P3Q1/PPB4P/R4RK1 w - - 0 1",
		"r1bq2rk/pp3pbp/2p1p1pQ/7P/3P4/2PB1N2/PP3PPR/2KR4 w - - 0 1",
		"5rk1/1ppb3p/p1pb4/6q1/3P1p1r/2P1R2P/PP1BQ1P1/5RKN w - - 0 1",
		"r1bqk2r/ppp1nppp/4p3/n5N1/2BPp3/P1P5/2P2PPP/R1BQK2R w KQkq - 0 1",
		"rnbqkb1r/pppp1ppp/8/4P3/6n1/7P/PPPNPPP1/R1BQKBNR b KQkq - 0 1",
	} {
		pos, info := newProbcutContractStateForFEN(t, fen, 8)
		// Any uneven evaluation makes the root change its mind now and then.
		info.evaluator.staticOracle = func(p *Position) int { return int(p.Hash()>>20%60) - 30 }
		s := info.history.v2state()
		var want, before Move
		lastDepth, lastBeta := 0, 0
		s.searchObserver = func(ply, _, _, beta int) {
			if ply != 0 || info.Stopped {
				return
			}
			if info.RootDepth == lastDepth && beta > lastBeta && info.RootDepth >= 5 {
				// The root failed high, so its hash entry holds the new best move. Stop here if it is a new one.
				best, _, _, _, _, ok := info.tt.Get(pos.Hash())
				if ok && best != EmptyMove && best != info.BestMove {
					want, before = best, info.BestMove
					info.Stopped = true
				}
			}
			lastDepth, lastBeta = info.RootDepth, beta
		}
		v2IterativeDeepening(pos, 8, nil, info)
		if want == EmptyMove {
			continue
		}
		changed++
		if info.BestMove != want {
			t.Errorf("%s: played %s from the iteration before; %s had just failed high at depth %d",
				fen, before.ToString(), want.ToString(), lastDepth)
		}
	}
	if changed == 0 {
		t.Fatal("no position changed its move")
	}
}
