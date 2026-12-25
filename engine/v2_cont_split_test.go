package engine

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestV2ContSplitSlots(t *testing.T) {
	quiet := NewMove(A2, A4, WhiteRook, NoPiece, NoType, 0)
	capture := NewMove(A2, A4, WhiteRook, BlackPawn, NoType, Capture)
	quietPromo := NewMove(A7, A8, WhitePawn, NoPiece, Queen, 0)
	capturePromo := NewMove(B7, A8, WhitePawn, BlackRook, Queen, Capture)
	reply := NewMove(B4, C4, BlackKing, NoPiece, NoType, 0)
	setSearchOptionForTest(t, &v2ContWeight4, 384)
	const bonus = 1024

	for mode := 0; mode <= 3; mode++ {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			setSearchOptionForTest(t, &v2ContSplit, mode)
			s := new(v2State)
			uncheckedQuiet := s.hist.continuation(quiet, false)
			uncheckedCapture := s.hist.continuation(capture, false)
			checkedQuiet := s.hist.continuation(quiet, true)
			checkedCapture := s.hist.continuation(capture, true)
			contexts := map[*v2ContTable]bool{
				uncheckedQuiet: true, uncheckedCapture: true,
				checkedQuiet: true, checkedCapture: true,
			}
			if want := [...]int{1, 2, 4, 4}[mode]; len(contexts) != want {
				t.Fatalf("distinct tables = %d, want %d", len(contexts), want)
			}
			if (uncheckedQuiet == uncheckedCapture) != (mode == 0) ||
				(uncheckedQuiet == checkedQuiet) != (mode < 2) ||
				(uncheckedCapture == checkedCapture) != (mode < 2) {
				t.Fatal("continuation contexts grouped incorrectly")
			}
			if (s.hist.continuation(quietPromo, false) == s.hist.continuation(capturePromo, false)) != (mode == 0) {
				t.Fatal("promotion-capture grouped incorrectly")
			}

			s.fr(1).cont = checkedCapture // cont4 at ply 4.
			s.updateCont(4, reply, bonus)
			pc, to := reply.MovingPiece(), reply.Destination()
			var want int16
			if mode == 3 {
				want = 384
			}
			if got := checkedCapture[pc][to]; got != want {
				t.Fatalf("cont4 entry = %d, want %d", got, want)
			}
			t.Logf("mode %d: %d contexts, cont4 = %d", mode, len(contexts), checkedCapture[pc][to])
			for table := range contexts {
				table[pc][to] = 100
			}
			s.clear()
			for table := range contexts {
				if table[pc][to] != 0 {
					t.Fatal("history clear left a continuation entry")
				}
			}
		})
	}
}

func TestV2ContSplitSearchAllocations(t *testing.T) {
	const depth = 3
	// The root follows a capture, so its very first node needs a split table.
	pos, info := newProbcutContractStateForFEN(t, "4k3/R7/8/8/8/8/8/4K3 b - - 0 1", depth)
	info.history.SetLastMovePlayed(NewMove(A1, A7, WhiteRook, BlackPawn, NoType, Capture))
	s := info.history.v2state()
	initial := *info
	search := func() {
		*info = initial
		info.tt.Clear()
		s.prepare(info)
		s.search(pos, info, depth, 0, -v2Inf, v2Inf, false)
		if info.Stopped || s.rootBest == EmptyMove {
			t.Fatal("search did not complete")
		}
	}

	setSearchOptionForTest(t, &v2ContSplit, 0)
	if got := testing.AllocsPerRun(5, search); got != 0 || s.hist.contSplit != [3]*v2ContByMove{} {
		t.Fatalf("mode 0: %.0f allocations per search, extra tables %v", got, s.hist.contSplit)
	}
	setSearchOptionForTest(t, &v2ContSplit, 2)
	// Reset the table pointers for each measured first search, including after the warm-up.
	cold := testing.AllocsPerRun(5, func() {
		s.hist.contSplit = [3]*v2ContByMove{}
		search()
	})
	if cold < 1 {
		t.Fatal("mode 2 first search did not allocate a continuation table")
	}
	t.Logf("mode 0: 0 allocations per search; mode 2 cold: %.0f", cold)
}

func TestV2ContSplitUCIModeChanges(t *testing.T) {
	setSearchOptionForTest(t, &v2ContSplit, 0)
	t.Setenv("NGN_TUNABLES", "1")
	uci := NewUCIEngine()
	var output bytes.Buffer
	uci.handleCommand("uci", &output)
	if !strings.Contains(output.String(), "option name V2_ContSplit type spin default 0 min 0 max 3\n") {
		t.Fatal("V2_ContSplit spin missing from UCI tunables")
	}
	for mode := 0; mode <= 3; mode++ {
		uci.handleCommand(fmt.Sprintf("setoption name V2_ContSplit value %d", mode), &output)
		if v2ContSplit != mode {
			t.Fatalf("UCI set mode %d, got %d", mode, v2ContSplit)
		}
		for _, position := range []string{
			"startpos moves e2e4 d7d5 e4d5",
			"startpos moves e2e4 f7f6 d1h5",
			"fen r1bqk2r/pppp1ppp/2n2n2/8/1b2P3/2N2N2/PPPP1PPP/R1BQKB1R w KQkq - 0 1",
		} {
			output.Reset()
			uci.handleCommand("position "+position, &output)
			legal := GenerateLegalMoves(uci.position)
			uci.handleCommand("go depth 10", &output)
			waitOwnBookSearchDone(t, uci)
			result := output.String()
			if !strings.Contains(result, "info depth 10 ") || strings.Contains(result, "info string error") {
				t.Fatalf("mode %d, %s: search failed: %s", mode, position, result)
			}
			line := strings.Split(strings.TrimSpace(result), "\n")
			best := strings.Fields(line[len(line)-1])
			if len(best) < 2 || best[0] != "bestmove" {
				t.Fatalf("mode %d, %s: missing bestmove: %s", mode, position, result)
			}
			found := false
			for _, move := range legal {
				found = found || move.ToString() == best[1]
			}
			if !found {
				t.Fatalf("mode %d, %s: illegal bestmove %s", mode, position, best[1])
			}
			t.Logf("mode %d, %s: %s", mode, position, best[1])
		}
	}
}
