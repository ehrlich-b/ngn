package engine

import "testing"

func TestV2MateWindowExactTT(t *testing.T) {
	const depth, ply = 2, 3
	pos, path := cuckooCycle(t)
	_, info := newProbcutContractStateForFEN(t, "6rk/8/8/8/8/8/8/KR6 b - - 3 1", depth)
	if err := info.evaluator.Reset(pos); err != nil {
		t.Fatal(err)
	}
	info.RepStack, info.RepStackLen = path.RepStack, path.RepStackLen
	s := info.history.v2state()
	s.prepare(info)
	info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), EmptyMove, 0, 10, Exact, false)

	// The mate floor narrows this PV window to a null window at ply 3.
	score := s.search(pos, info, depth, ply, -MATE_VALUE, -MATE_VALUE+4, false)
	t.Logf("score=%d nodes=%d", score, info.Nodes)
	if score != 0 || info.Nodes != 0 || info.Stopped {
		t.Fatalf("score=%d nodes=%d stopped=%t, want an immediate exact TT cutoff", score, info.Nodes, info.Stopped)
	}
}
