package engine

import "testing"

func TestV2QuietTTThreatHistory(t *testing.T) {
	const depth = 2
	pos, info := newProbcutContractStateForFEN(t, "4k3/8/8/8/4p3/8/8/4K1N1 w - - 0 1", depth)
	s := info.history.v2state()
	s.prepare(info)
	move := adapterLegalMove(t, pos, "g1f3") // Black's e4 pawn attacks f3.
	buckets := &s.hist.main[White][move.Source()][move.Destination()]
	key := s.key(pos.Hash(), pos.HalfMoveClock)
	info.tt.Set(key, move, 0, depth, Exact, true)
	var childSlot *int16
	info.evaluator.staticOracle = func(p *Position) int {
		child := s.fr(1)
		if p.Turn() == Black && child.move == move && childSlot == nil {
			childSlot = child.mainHist
		}
		return 0
	}
	s.search(pos, info, depth, 0, -v2Inf, v2Inf, false)
	if childSlot != &buckets[2] {
		t.Fatal("searched quiet TT move should use bucket 2 (destination threatened)")
	}
	t.Log("searched quiet TT move uses threat bucket 2")

	*buckets = [4]int16{}
	info.tt.Set(key, move, scoreToTT(100, 1), depth, LowerBound, false)
	if score := s.node(pos, info, s.fr(1), &v2Picker{}, pos.Hash(), depth, 1, 99, 100, false, false, false, 0); score != 100 {
		t.Fatalf("wanted TT cutoff at 100, got %d", score)
	}
	if buckets[0] != 0 || buckets[2] != int16(v2HistBonus(depth)) {
		t.Fatalf("quiet TT cutoff wrote unexpected buckets: %v", *buckets)
	}
	t.Logf("quiet TT cutoff wrote history buckets %v", *buckets)
}
