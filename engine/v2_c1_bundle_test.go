package engine

import (
	"fmt"
	"strings"
	"testing"
)

func TestV2C1UCI(t *testing.T) {
	for _, mode := range []string{"", "0", "true", "1"} {
		t.Setenv("NGN_TUNABLES", mode)
		for _, spin := range []struct {
			name               string
			value              *int
			def, min, max, arm int
		}{
			{"V2_FDRv2", &v2FDRv2, 0, 0, 1, 1},
			{"V2_RFPCutMiss", &v2RFPCutMiss, 0, 0, 1, 1},
			{"V2_RFPReturn3", &v2RFPReturn3, 0, 0, 1, 1},
			{"V2_TTPCAll", &v2TTPCAll, 0, 0, 1, 1},
			{"V2_FullDepthRed", &v2FullDepthRed, 0, 0, 8192, 3072},
			{"V2_TTProbCutMargin", &v2TTProbCutMargin, 0, 0, 1000, 390},
			{"V2_ParentStatPrune", &v2ParentStatPrune, 0, 0, 1, 1},
			{"V2_ParentStatDiv", &v2ParentStatDiv, 256, 64, 2048, 610},
			{"V2_QAlphaSEE", &v2QAlphaSEE, 0, 0, 1, 1},
		} {
			t.Run(mode+"/"+spin.name, func(t *testing.T) {
				setSearchOptionForTest(t, spin.value, spin.def)
				commands := "uci\n"
				if mode == "1" {
					commands += fmt.Sprintf("debug on\nsetoption name %s value %d\ngetoption name %s\n", spin.name, spin.arm, spin.name)
				}
				output := runUCI(t, commands+"quit\n")
				option := "option name " + spin.name + " "
				declaration := fmt.Sprintf("%stype spin default %d min %d max %d\n", option, spin.def, spin.min, spin.max)
				value := fmt.Sprintf("info string option current: %s = %d\n", spin.name, spin.arm)
				if mode == "1" {
					if !strings.Contains(output, declaration) || !strings.Contains(output, value) {
						t.Fatalf("missing %q or %q", declaration, value)
					}
					t.Logf("%s bundle value %d", strings.TrimSpace(declaration), spin.arm)
				} else if strings.Contains(output, option) {
					t.Fatalf("spin %s advertised with NGN_TUNABLES=%q", spin.name, mode)
				}
			})
		}
	}
}

func TestV2C1FullDepthRed(t *testing.T) {
	setSearchOptionForTest(t, &v2LRCut, 4096)
	const checked = "r3k3/pp6/8/8/8/8/6PP/4K2r w - - 0 1"
	for _, tc := range []struct {
		name, fen, move string
		depth, ply      int
		pv, excluded    bool
		reduces         bool
	}{
		{"non-LMR zero window", v2LMRTestFEN, "h2h3", 4, 1, false, false, true},
		{"root", v2LMRTestFEN, "h2h3", 4, 0, false, false, false},
		{"first PV move", v2LMRTestFEN, "h2h3", 4, 1, true, false, false},
		{"one ply left", v2LMRTestFEN, "h2h3", 2, 1, false, false, false},
		{"in check", checked, "e1d2", 4, 1, false, false, false},
		{"checking move", "4k3/pp6/8/8/8/8/6PP/R5K1 w - - 0 1", "a1e1", 4, 1, false, false, false},
		{"singular verification", v2LMRTestFEN, "h2h3", 4, 1, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, option := range []int{0, 3072, 8192} {
				setSearchOptionForTest(t, &v2FullDepthRed, option)
				pos, info := newProbcutContractStateForFEN(t, tc.fen, tc.depth)
				s := info.history.v2state()
				s.prepare(info)
				move := adapterLegalMove(t, pos, tc.move)
				key := s.key(pos.Hash(), pos.HalfMoveClock)
				info.tt.Set(key, move, 0, 1, UpperBound, false)
				if tc.excluded {
					s.fr(tc.ply).excluded = move
					s.fr(tc.ply).staticEval = 0
				}
				first := -1
				s.searchObserver = func(ply, depth, _, _ int) {
					if ply == tc.ply+1 && first < 0 {
						first = depth
					}
				}
				alpha := 49
				if tc.pv {
					alpha = -50
				}
				s.search(pos, info, tc.depth, tc.ply, alpha, 50, true)
				want := tc.depth - 1
				if tc.excluded {
					// A singular verification ignores the TT, so the legacy no-TT reduction applies.
					want--
				}
				if tc.reduces && option == 3072 {
					want--
				}
				if first != want {
					t.Fatalf("spin=%d first child depth=%d, want %d", option, first, want)
				}
				t.Logf("spin=%d first child depth=%d", option, first)
			}
		})
	}
}

func TestV2C1TTProbCutMargin(t *testing.T) {
	const depth, beta, margin = 6, 20, 390
	for _, tc := range []struct {
		name                              string
		ttDepth, ttScore, beta, clock     int
		bound                             NodeType
		pv, inCheck, root, excluded, cuts bool
	}{
		{name: "lower at depth and margin boundary", ttDepth: 2, ttScore: beta + margin, bound: LowerBound, cuts: true},
		{name: "exact is also a lower bound", ttDepth: 2, ttScore: beta + margin + 1, bound: Exact, cuts: true},
		{name: "too shallow", ttDepth: 1, ttScore: beta + margin, bound: LowerBound},
		{name: "below margin", ttDepth: 2, ttScore: beta + margin - 1, bound: LowerBound},
		{name: "upper bound", ttDepth: 2, ttScore: beta + margin, bound: UpperBound},
		{name: "PV", ttDepth: 2, ttScore: beta + margin, bound: LowerBound, pv: true},
		{name: "in check", ttDepth: 2, ttScore: beta + margin, bound: LowerBound, inCheck: true},
		{name: "root", ttDepth: 2, ttScore: beta + margin, bound: LowerBound, root: true},
		{name: "excluded move", ttDepth: 2, ttScore: beta + margin, bound: LowerBound, excluded: true},
		{name: "mate score", ttDepth: 2, ttScore: MATE_IN_MAX, bound: LowerBound},
		{name: "mate window", ttDepth: 2, ttScore: beta + margin, beta: -MATE_IN_MAX, bound: LowerBound},
		{name: "near fifty-move draw", ttDepth: 2, ttScore: beta + margin, bound: LowerBound, clock: 90},
		{name: "TT miss"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, option := range []int{0, margin} {
				setSearchOptionForTest(t, &v2TTProbCutMargin, option)
				fen := v2LMRTestFEN
				if tc.inCheck {
					fen = "r3k3/pp6/8/8/8/8/6PP/4K2r w - - 0 1"
				}
				pos, info := newProbcutContractStateForFEN(t, fen, depth)
				s := info.history.v2state()
				s.prepare(info)
				pos.HalfMoveClock = uint8(tc.clock)
				ply := 1
				if tc.root {
					ply = 0
				}
				if tc.excluded {
					s.fr(ply).excluded = adapterLegalMove(t, pos, "h2h3")
					s.fr(ply).staticEval = 0
				}
				if tc.bound != 0 {
					info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), EmptyMove, scoreToTT(tc.ttScore, ply), int8(tc.ttDepth), tc.bound, false)
				}
				window := beta
				if tc.beta != 0 {
					window = tc.beta
				}
				alpha := window - 1 - b2i(tc.pv)
				score := s.search(pos, info, depth, ply, alpha, window, false)
				cut := score == window+margin && info.Nodes == 0
				if cut != (tc.cuts && option == margin) {
					t.Fatalf("spin=%d score=%d nodes=%d, cutoff=%t", option, score, info.Nodes, cut)
				}
				t.Logf("spin=%d score=%d nodes=%d shallow cutoff=%t", option, score, info.Nodes, cut)
			}
		})
	}
}

func TestV2C1ParentStatPrune(t *testing.T) {
	for _, tc := range []struct {
		name, fen                    string
		stat                         int32
		divisor                      int
		selfEval, depth              int
		rfp, cut, pv, excluded, null bool
		wantOff, wantOn              bool
	}{
		{name: "negative stat makes RFP easier", stat: -4096, selfEval: 96, depth: 3, rfp: true, wantOn: true},
		{name: "positive stat makes RFP harder", stat: 4096, selfEval: 110, depth: 3, rfp: true, wantOff: true},
		{name: "larger divisor reduces negative RFP adjustment", stat: -4096, divisor: 610, selfEval: 96, depth: 3, rfp: true},
		{name: "zero stat leaves RFP alone", selfEval: 110, depth: 3, rfp: true, wantOff: true, wantOn: true},
		{name: "PV blocks RFP", stat: -4096, selfEval: 100, depth: 3, rfp: true, pv: true},
		{name: "check blocks RFP", fen: "r3k3/pp6/8/8/8/8/6PP/4K2r w - - 0 1", stat: -4096, selfEval: 100, depth: 3, rfp: true},
		{name: "excluded move blocks RFP", stat: -4096, selfEval: 100, depth: 3, rfp: true, excluded: true},
		{name: "good parent move blocks NMP", stat: v2HistLimit / 2, selfEval: 300, depth: 4, cut: true, wantOff: true},
		{name: "below NMP stat limit", stat: v2HistLimit/2 - 1, selfEval: 300, depth: 4, cut: true, wantOff: true, wantOn: true},
		{name: "null parent blocks NMP", selfEval: 300, depth: 4, cut: true, null: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setSearchOptionForTest(t, &v2RFPMul, 52)
			setSearchOptionForTest(t, &v2RFPImprove, 50)
			setSearchOptionForTest(t, &v2NMPAllNodes, 0)
			if tc.divisor != 0 {
				setSearchOptionForTest(t, &v2ParentStatDiv, tc.divisor)
			}
			if !tc.rfp {
				setSearchOptionForTest(t, &v2RFPDepth, 0)
			}
			for _, option := range []int{0, 1} {
				setSearchOptionForTest(t, &v2ParentStatPrune, option)
				fen := tc.fen
				if fen == "" {
					fen = v2LMRTestFEN
				}
				pos, info := newProbcutContractStateForFEN(t, fen, tc.depth)
				s := info.history.v2state()
				s.prepare(info)
				const ply = 1
				frame, child := s.fr(ply), s.fr(ply+1)
				frame.statScore, frame.isNull = tc.stat, tc.null
				if tc.excluded {
					frame.excluded = adapterLegalMove(t, pos, "h2h3")
					frame.staticEval = tc.selfEval
				}
				child.statScore = 12345
				info.evaluator.staticOracle = func(p *Position) int {
					if p.Turn() == White {
						return tc.selfEval
					}
					return -tc.selfEval
				}
				sawNull := false
				s.searchObserver = func(ply, _, _, _ int) {
					if ply == 2 && child.isNull {
						sawNull = true
						if child.statScore != 0 {
							t.Fatal("null move inherited a statScore")
						}
					}
				}
				score := s.search(pos, info, tc.depth, ply, -1-b2i(tc.pv), 0, tc.cut)
				got := sawNull
				if tc.rfp {
					got = info.Nodes == 0 && score == tc.selfEval/2
				}
				want := tc.wantOff
				if option == 1 {
					want = tc.wantOn
				}
				if got != want {
					t.Fatalf("spin=%d pruning=%t, want %t (score=%d nodes=%d)", option, got, want, score, info.Nodes)
				}
				t.Logf("spin=%d RFP/NMP fired=%t", option, got)
			}
		})
	}
}

func TestV2C1FrameState(t *testing.T) {
	for _, option := range []int{0, 1} {
		t.Run(fmt.Sprintf("spin=%d", option), func(t *testing.T) {
			setSearchOptionForTest(t, &v2ParentStatPrune, option)
			pos, info := newProbcutContractState(t, 5)
			s := info.history.v2state()
			for i := range s.frames {
				s.frames[i].statScore = 123
			}
			s.prepare(info)
			for i, frame := range s.frames {
				if frame.statScore != 0 {
					t.Fatalf("prepare left statScore on frame %d", i)
				}
			}
			const ply = 1
			move := adapterLegalMove(t, pos, "a1a7")
			s.hist.capture[move.MovingPiece()][move.Destination()][v2CapturedType(move)] = 321
			key := s.key(pos.Hash(), pos.HalfMoveClock)
			child := s.fr(ply + 1)
			s.searchObserver = func(ply, _, _, _ int) {
				if ply == 2 && child.move == move && child.statScore != int32(321*option) {
					t.Fatalf("main search statScore=%d, want %d", child.statScore, 321*option)
				}
			}
			s.search(pos, info, 1, ply, -1, 0, false)
			if child.move != move {
				t.Fatal("main search did not try the fixture capture")
			}

			for _, path := range []string{"ProbCut", "qloop"} {
				t.Run(path, func(t *testing.T) {
					pos, info := newProbcutContractState(t, 5)
					s := info.history.v2state()
					s.prepare(info)
					child := s.fr(ply + 1)
					child.statScore = 123
					s.fr(ply).staticEval = 0
					seen := false
					info.evaluator.staticOracle = func(p *Position) int {
						if p.Turn() == Black {
							seen = true
							if child.statScore != 0 {
								t.Fatalf("%s inherited a statScore", path)
							}
						}
						return 0
					}
					if path == "ProbCut" {
						s.probCut(pos, info, s.fr(ply), &s.pickers[0], key, 5, 5, ply, 0, false)
					} else {
						s.qsearch(pos, info, ply, 10, 20)
					}
					if !seen {
						t.Fatalf("%s never evaluated the fixture capture", path)
					}
				})
			}
		})
	}
}

func TestV2C1QAlphaSEE(t *testing.T) {
	const contested = "4k3/8/2p5/1p6/P7/8/8/4K2R w - - 0 1"
	for _, tc := range []struct {
		name, fen, move string
		alpha           int
		ttMove, prunes  bool
	}{
		{"statically equal exchange below alpha", contested, "a4b5", 200, false, true},
		{"equal exchange at the threshold", contested, "a4b5", 161, false, false},
		{"capture wins enough material", "4k3/8/8/1p6/P7/8/8/4K2R w - - 0 1", "a4b5", 200, false, false},
		{"TT capture", contested, "a4b5", 200, true, false},
		{"checking capture", "8/8/k1p5/1p6/P7/8/8/4K2R w - - 0 1", "a4b5", 200, false, false},
		{"check evasion", "4k3/8/8/8/8/8/4r3/4K3 w - - 0 1", "e1e2", 200, false, false},
		{"promotion", "4k3/P7/8/8/8/8/8/4K2R w - - 0 1", "a7a8q", 200, false, false},
		{"en passant", "4k3/4p3/8/2Pp4/8/8/8/4K2R w - d6 0 1", "c5d6", 200, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setSearchOptionForTest(t, &v2QFutility, 161)
			setSearchOptionForTest(t, &v2QSEE, -30)
			for _, option := range []int{0, 1} {
				setSearchOptionForTest(t, &v2QAlphaSEE, option)
				pos, info := newProbcutContractStateForFEN(t, tc.fen, 1)
				s := info.history.v2state()
				s.prepare(info)
				move := adapterLegalMove(t, pos, tc.move)
				child := probcutChild(t, pos, move)
				const ply = 1
				if tc.ttMove {
					info.tt.Set(s.key(pos.Hash(), pos.HalfMoveClock), move, int16(tc.alpha+1), 0, UpperBound, false)
				}
				seen := false
				info.evaluator.transitionObserver = func(p *Position, e *workerEvaluator) {
					if e.evaluationDepth() == 1 && p.Hash() == child.Hash() {
						seen = true
					}
				}
				s.qsearch(pos, info, ply, tc.alpha, tc.alpha+1)
				if seen == (option != 0 && tc.prunes) {
					t.Fatalf("spin=%d capture searched=%t; SEE=%d", option, seen, staticExchangeEvaluation(pos, move))
				}
				t.Logf("spin=%d move=%s searched=%t", option, tc.move, seen)
			}
		})
	}
	t.Run("futility base above alpha cannot supply a cutoff", func(t *testing.T) {
		setSearchOptionForTest(t, &v2QFutility, 161)
		setSearchOptionForTest(t, &v2QSEE, -30)
		const alpha = 150
		for _, option := range []int{0, 1} {
			setSearchOptionForTest(t, &v2QAlphaSEE, option)
			pos, info := newProbcutContractStateForFEN(t, "r3k3/p7/8/8/8/8/8/R3K3 w - - 0 1", 1)
			s := info.history.v2state()
			s.prepare(info)
			if score := s.qsearch(pos, info, 1, alpha, alpha+1); score != 0 {
				t.Fatalf("spin=%d returned %d from a losing capture, want stand pat 0", option, score)
			}
		}
	})
}
