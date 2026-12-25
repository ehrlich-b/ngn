//go:build ngn_s2_diag

package engine

import (
	"strconv"
	"testing"
)

func TestS2DiagAccounting(t *testing.T) {
	setSearchOptionForTest(t, &SearchV2, 1)
	setSearchOptionForTest(t, &v2GoodCaptFP, 0)
	const depth = 6
	for _, once := range []int{0, 1} {
		setSearchOptionForTest(t, &NodeCountOnce, once)
		for _, fen := range []string{
			"rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1",
			"r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1",
			"4k3/8/8/8/8/8/4r3/3QK3 w - - 0 1",
		} {
			for _, rfpDepth := range []int{9, 0} {
				setSearchOptionForTest(t, &v2RFPDepth, rfpDepth)
				searcher, err := NewSearchEngineWithHash(1)
				if err != nil {
					t.Fatal(err)
				}
				if err := searcher.ConfigureThreads(1); err != nil {
					t.Fatal(err)
				}
				if err := searcher.SelectHCEEvaluator(); err != nil {
					t.Fatal(err)
				}
				info := searcher.SearchIterativeDeepening(n3cPosition(t, fen), depth, nil)
				if info.Depth != depth || info.EffectiveThreads != 1 || info.QNodes == 0 || info.LegalChildren == 0 {
					t.Fatalf("incomplete search for %s: depth=%d threads=%d q=%d children=%d",
						fen, info.Depth, info.EffectiveThreads, info.QNodes, info.LegalChildren)
				}
				requireS2DiagAccounting(t, info)
				var rfp uint64
				for _, bucket := range info.s2diag {
					rfp += bucket[s2RFPHits]
				}
				t.Logf("NodeCountOnce=%d V2_RFPDepth=%d qentries=%d children=%d rfp_hits=%d fen=%s",
					once, rfpDepth, info.QNodes, info.LegalChildren, rfp, fen)
				if (rfp > 0) != (rfpDepth > 0) {
					t.Fatalf("V2_RFPDepth=%d yielded %d hits on %s", rfpDepth, rfp, fen)
				}
			}
		}
	}
}

func TestS2DiagGoodCaptFP(t *testing.T) {
	const fen = "2n5/1P5k/8/8/n6p/8/8/R3K2R w - - 0 1"
	const depth, ply, alpha = 3, 1, 880
	for _, margin := range []int{0, 200} {
		t.Run(strconv.Itoa(margin), func(t *testing.T) {
			setSearchOptionForTest(t, &v2GoodCaptFP, margin)
			pos, info := newProbcutContractStateForFEN(t, fen, depth)
			s := info.history.v2state()
			s.prepare(info)
			tt := adapterLegalMove(t, pos, "e1d1")
			info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), tt, 0, 0, LowerBound, false)
			s.search(pos, info, depth, ply, alpha, alpha+1, false)
			requireS2DiagAccounting(t, info)
			hits := info.s2diag[depth][s2GoodCaptFPHits]
			t.Logf("V2_GoodCaptFP=%d depth=%d hits=%d", margin, depth, hits)
			if (hits > 0) != (margin > 0) {
				t.Fatalf("V2_GoodCaptFP=%d yielded %d hits", margin, hits)
			}
		})
	}
}

func TestS2DiagBadNoisyFutilitySkips(t *testing.T) {
	const fen = "r3k3/p7/8/7r/7p/8/8/Q3K2R w - - 0 1"
	const depth, ply, alpha = 2, 1, 600
	pos, info := newProbcutContractStateForFEN(t, fen, depth)
	s := info.history.v2state()
	s.prepare(info)
	ttMove := adapterLegalMove(t, pos, "e1d1")
	info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), ttMove, 0, 0, LowerBound, false)

	// Rooks defend both pawn captures (a1a7 and h1h4), sending them to the bad-noisy stage.
	s.search(pos, info, depth, ply, alpha, alpha+1, false)
	bucket := info.s2diag[depth]
	if hits, skips := bucket[s2BNFPHits], bucket[s2BNFPSkips]; hits != 1 || skips != 2 {
		t.Fatalf("bad-noisy futility hits=%d, skips=%d, want 1 hit and 2 skips", hits, skips)
	}
}

func requireS2DiagAccounting(t *testing.T, info *SearchInfo) {
	t.Helper()
	if got := info.s2diag[0][s2Entries]; got != info.QNodes {
		t.Fatalf("qsearch entries=%d, want %d", got, info.QNodes)
	}
	var children uint64
	for depth, bucket := range info.s2diag {
		children += bucket[s2Children]
		for _, pair := range [][2]s2DiagEvent{
			{s2TTHits, s2TTProbes}, {s2TTCuts, s2TTHits}, {s2FirstCuts, s2BetaCuts},
			{s2RazorHits, s2RazorTries}, {s2RFPHits, s2RFPTries}, {s2NullHits, s2NullTries},
			{s2ProbCutHits, s2ProbCutTries}, {s2LMPHits, s2LMPTries}, {s2FutilityHits, s2FutilityTries},
			{s2HistoryHits, s2HistoryTries}, {s2QuietSEEHits, s2QuietSEETries}, {s2NoisySEEHits, s2NoisySEETries},
			{s2BNFPHits, s2BNFPTries}, {s2GoodNoisyFPHits, s2GoodNoisyFPTries}, {s2GoodCaptFPHits, s2GoodCaptFPTries},
			{s2QInCheck, s2Entries}, {s2QStandHits, s2QStandTries},
			{s2QDeltaHits, s2QDeltaTries}, {s2QSEEHits, s2QSEETries},
		} {
			if bucket[pair[0]] > bucket[pair[1]] {
				t.Errorf("depth %d: %s=%d exceeds %s=%d", depth, s2DiagNames[pair[0]], bucket[pair[0]], s2DiagNames[pair[1]], bucket[pair[1]])
			}
		}
		if bucket[s2QEvasionPruned]+bucket[s2QEvasionSearched] > bucket[s2QEvasionTries] {
			t.Errorf("depth %d: more evasions pruned and searched than tried", depth)
		}
		if depth > 0 && bucket[s2TTProbes] > bucket[s2Entries] {
			t.Errorf("depth %d: more TT probes than main-search entries", depth)
		}
	}
	if children != info.LegalChildren {
		t.Errorf("children=%d, want %d", children, info.LegalChildren)
	}
}
