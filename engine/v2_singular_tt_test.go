package engine

import "testing"

// A cut node without a hash move searches its first move one ply less. A singular search has a hash move and only leaves
// it out, but it used to count as a node without one, so the test for a better alternative was a ply shallower.
func TestV2SingularSearchKeepsFullDepth(t *testing.T) {
	setOption(t, "V2_SingularTT")
	const ply, depth, ttScore = 1, 10, 100
	pos, info, s := v2LMRTestState(t, depth)
	info.evaluator.staticOracle = func(*Position) int { return 0 }
	move := adapterLegalMove(t, pos, "h2h3")
	info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), move, ttScore, depth-1, LowerBound, false)
	first := -1
	s.searchObserver = func(at, d, _, _ int) {
		if at == ply+1 && first < 0 && s.fr(ply).excluded == move && !s.fr(at).isNull {
			first = d
		}
	}
	s.search(pos, info, depth, ply, 499, 500, true)
	if want := (depth-1)/2 - 1; first != want {
		t.Fatalf("the first alternative to the hash move was searched to depth %d, want %d", first, want)
	}
}
