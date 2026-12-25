package engine

import "testing"

func TestV2QLateCaptureLimit(t *testing.T) {
	const fen = "4k3/8/8/p1p1p1p1/1P1P3P/8/8/4R1K1 w - - 0 1"
	for _, tc := range []struct {
		name          string
		previous      Move
		null          bool
		keepRecapture bool
	}{
		{name: "plain"},
		{name: "recapture", previous: NewMove(C6, C5, BlackPawn, NoPiece, NoType, 0), keepRecapture: true},
		{name: "null", previous: NewMove(C6, C5, BlackPawn, NoPiece, NoType, 0), null: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, limit := range []int{0, 1} {
				setSearchOptionForTest(t, &v2QLateCaptureLimit, limit)
				pos, info := newProbcutContractStateForFEN(t, fen, 1)
				s := info.history.v2state()
				s.prepare(info)
				if pos.IsInCheck() {
					t.Fatal("fixture starts in check")
				}
				const ply = 1
				s.fr(ply).move, s.fr(ply).isNull = tc.previous, tc.null
				const alpha = 215 // The fixture evaluator returns zero.
				first := adapterLegalMove(t, pos, "b4a5")
				checking := adapterLegalMove(t, pos, "e1e5")
				if !wave2GivesCheck(&pos.Board, checking) || wave2GivesCheck(&pos.Board, first) {
					t.Fatal("fixture needs a plain first capture and a later checking capture")
				}
				info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), first, int16(alpha+1), 0, UpperBound, false)
				searched := make(map[uint64]bool)
				info.evaluator.transitionObserver = func(child *Position, evaluator *workerEvaluator) {
					if evaluator.evaluationDepth() == 1 {
						searched[child.Hash()] = true
					}
				}
				score := s.qsearch(pos, info, ply, alpha, alpha+1)
				for _, m := range GenerateLegalMoves(pos) {
					if !m.IsCapture() {
						continue
					}
					want := limit == 0 || m == first || m == checking ||
						(tc.keepRecapture && m.Destination() == C5)
					if got := searched[probcutChild(t, pos, m).Hash()]; got != want {
						t.Errorf("limit=%d move=%s searched=%t, want %t (score=%d alpha=%d)", limit, m.ToString(), got, want, score, alpha)
					}
				}
				if limit == 0 && len(searched) < 4 {
					t.Errorf("only %d captures searched at limit 0", len(searched))
				}
				eligible, skips := info.s2diag.qLateCaptureCounts()
				if s2DiagEnabled && (eligible == 0 || (skips > 0) != (limit > 0) || skips > eligible) {
					t.Errorf("limit=%d eligible=%d skips=%d", limit, eligible, skips)
				}
				t.Logf("limit=%d searched=%d eligible=%d skips=%d", limit, len(searched), eligible, skips)
			}
		})
	}
}
