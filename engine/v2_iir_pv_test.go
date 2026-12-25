package engine

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestV2IIRPVDepth(t *testing.T) {
	const quiet = "4k3/7p/8/8/8/8/P7/4K3 w - - 0 1"
	const check = "4k3/7p/8/8/8/8/P3r3/4K3 w - - 0 1"
	setSearchOptionForTest(t, &v2IIRDepth, 4)
	setSearchOptionForTest(t, &v2RFPDepth, 0)

	for _, minimum := range []int{0, 2} {
		setSearchOptionForTest(t, &v2IIRPVDepth, minimum)
		for _, tc := range []struct {
			name, fen, tt, excluded string
			depth, ply, alpha, beta int
			cut                     bool
		}{
			{"eligible", quiet, "", "", 2, 1, -100, 100, false},
			{"third ply", quiet, "", "", 3, 1, -100, 100, false},
			{"below minimum", quiet, "", "", 1, 1, -100, 100, false},
			{"TT move", quiet, "a2a3", "", 2, 1, -100, 100, false},
			{"cut node", quiet, "", "", 2, 1, 100, 101, true},
			{"in check", check, "", "", 2, 1, -100, 100, false},
			{"alpha at mate boundary", quiet, "", "", 2, 1, -MATE_IN_MAX, 100, false},
			{"beta at mate boundary", quiet, "", "", 2, 1, -100, MATE_IN_MAX, false},
			{"existing IIR", quiet, "", "", 4, 1, -100, 100, false},
			{"root", quiet, "", "", 2, 0, -100, 100, false},
			{"excluded move", quiet, "", "a2a3", 2, 1, -100, 100, false},
		} {
			t.Run(fmt.Sprintf("D%d/%s", minimum, tc.name), func(t *testing.T) {
				pos, info := newProbcutContractStateForFEN(t, tc.fen, tc.depth)
				s := info.history.v2state()
				s.prepare(info)
				if tc.tt != "" {
					move := adapterLegalMove(t, pos, tc.tt)
					info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), move, 0, 0, Exact, false)
				}
				if tc.excluded != "" {
					s.fr(tc.ply).excluded = adapterLegalMove(t, pos, tc.excluded)
				}

				firstChildDepth := -1
				s.searchObserver = func(ply, depth, _, _ int) {
					if ply == tc.ply+1 && firstChildDepth == -1 {
						firstChildDepth = depth
						info.Stopped = true // Isolate the constructed node from descendant reductions.
					}
				}
				s.search(pos, info, tc.depth, tc.ply, tc.alpha, tc.beta, tc.cut)

				newReduction := minimum != 0 && (tc.name == "eligible" || tc.name == "third ply")
				wantChildDepth := tc.depth - 1
				if newReduction || tc.name == "existing IIR" {
					wantChildDepth--
				}
				if firstChildDepth != wantChildDepth {
					t.Errorf("first child depth = %d, want %d", firstChildDepth, wantChildDepth)
				}
				if s2DiagEnabled {
					var report bytes.Buffer
					info.s2diag.report(&report)
					const bucketPrefix = "info string s2diag_bucket depth="
					buckets := 0
					for _, line := range strings.Split(strings.TrimSpace(report.String()), "\n") {
						if !strings.HasPrefix(line, bucketPrefix) {
							continue
						}
						buckets++
						want := "iir_pv_reductions=0"
						if newReduction && strings.HasPrefix(line, fmt.Sprintf("%s%d ", bucketPrefix, tc.depth)) {
							want = "iir_pv_reductions=1"
						}
						if !strings.Contains(" "+line+" ", " "+want+" ") {
							t.Errorf("want %s in %s", want, line)
						}
					}
					if buckets != 8 {
						t.Errorf("reported %d diagnostic buckets, want 8", buckets)
					}
				}
			})
		}
	}
}

func TestV2EarlyIIR(t *testing.T) {
	const fen = "4k3/7p/8/8/8/8/P7/4K3 w - - 1 1"
	setSearchOptionForTest(t, &v2IIRDepth, 4)
	setSearchOptionForTest(t, &v2IIRPVDepth, 2)
	setSearchOptionForTest(t, &v2RFPDepth, 0)
	setSearchOptionForTest(t, &v2LRNoTTCutRed, 0)
	setSearchOptionForTest(t, &v2FullDepthRed, 0)

	for _, tc := range []struct {
		name                        string
		pvDrop, cutMode, depth, ply int
		cut, tt, excluded, selected bool
		bound                       NodeType
		childDepth                  int // -1 means quiescence at the node itself.
	}{
		{name: "both off PV", depth: 5, ply: 1, childDepth: 3},
		{name: "both off cut", depth: 7, ply: 1, cut: true, childDepth: 5},
		{name: "PV drop", pvDrop: 3, depth: 5, ply: 1, childDepth: 1},
		{name: "PV quiescence", pvDrop: 3, depth: 2, ply: 1, childDepth: -1},
		{name: "TT move with floor off", depth: 1, ply: 2, tt: true, childDepth: 0},
		{name: "TT move at floor boundary", pvDrop: 3, depth: 1, ply: 2, tt: true, childDepth: 1},
		{name: "TT move beyond floor boundary", pvDrop: 3, depth: 1, ply: 3, tt: true, childDepth: 0},
		{name: "cut without TT move", cutMode: 1, depth: 7, ply: 1, cut: true, childDepth: 4},
		{name: "cut below threshold", cutMode: 1, depth: 6, ply: 1, cut: true, childDepth: 5},
		{name: "cut with upper bound", cutMode: 1, depth: 7, ply: 1, cut: true, tt: true, bound: UpperBound, childDepth: 5},
		{name: "cut with lower bound", cutMode: 1, depth: 7, ply: 1, cut: true, tt: true, bound: LowerBound, childDepth: 6},
		{name: "cut only preserves shallow PV", cutMode: 1, depth: 3, ply: 1, childDepth: 1},
		{name: "cut only preserves deep PV", cutMode: 1, depth: 5, ply: 1, childDepth: 3},
		{name: "both on PV", pvDrop: 3, cutMode: 1, depth: 5, ply: 1, childDepth: 1},
		{name: "excluded move", pvDrop: 3, cutMode: 1, depth: 3, ply: 1, excluded: true, childDepth: 2},
		{name: "ordinary root quiescence", pvDrop: 3, depth: 3, childDepth: -1},
		{name: "selected root", pvDrop: 3, cutMode: 1, depth: 3, selected: true, childDepth: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setSearchOptionForTest(t, &v2IIRPVDrop, tc.pvDrop)
			setSearchOptionForTest(t, &v2IIRCutMode, tc.cutMode)
			pos, info := newProbcutContractStateForFEN(t, fen, tc.depth)
			info.RootDepth = 1
			s := info.history.v2state()
			s.prepare(info)
			move := adapterLegalMove(t, pos, "a2a3")
			if tc.tt {
				info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), move, 0, 0, tc.bound, false)
			}
			if tc.excluded {
				s.fr(tc.ply).excluded = move
			}
			if tc.selected {
				s.rootSelection = &v2RootSelection{moves: []Move{move}}
			}
			firstChildDepth := -1
			s.searchObserver = func(ply, depth, _, _ int) {
				if ply == tc.ply+1 && firstChildDepth == -1 {
					firstChildDepth = depth
					info.Stopped = true
				}
			}
			alpha, beta := -100, 100
			if tc.cut {
				alpha = beta - 1
			}
			s.search(pos, info, tc.depth, tc.ply, alpha, beta, tc.cut)
			if firstChildDepth != tc.childDepth {
				t.Errorf("first child depth = %d, want %d", firstChildDepth, tc.childDepth)
			}
			if tc.childDepth == -1 && (info.QNodes == 0 || info.RepStackLen != 0 || s.top != 0) {
				t.Errorf("quiescence handoff did not unwind: qnodes=%d repetition=%d top=%d", info.QNodes, info.RepStackLen, s.top)
			}
		})
	}
}

func TestV2EarlyIIRDeepensAfterRootQuiescence(t *testing.T) {
	setSearchOptionForTest(t, &v2IIRPVDrop, 3)
	setSearchOptionForTest(t, &v2IIRCutMode, 0)
	const depth = 4
	pos, info := newProbcutContractStateForFEN(t, "4k3/7p/8/8/8/8/P7/4K3 w - - 1 1", depth)
	v2IterativeDeepening(pos, depth, nil, info)
	if info.QNodes == 0 || info.Depth != depth || info.BestMove == EmptyMove {
		t.Fatalf("qnodes=%d depth=%d bestmove=%s", info.QNodes, info.Depth, info.BestMove.ToString())
	}
}
