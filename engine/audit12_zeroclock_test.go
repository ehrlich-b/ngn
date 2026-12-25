package engine

import "testing"

func TestAudit12ZeroClockIsNotInfinite(t *testing.T) {
	for _, command := range []string{
		"wtime 0 btime 0", "wtime 0 btime 0 winc 100 binc 100", "movetime 0", "wtime 0 btime 0 movestogo 1",
		"wtime 99999999999999999999 btime 1000", "movetime -5",
	} {
		params := parseSearchParams(audit12Fields(command))
		if params.Infinite {
			t.Errorf("go %s was read as go infinite", command)
		}
	}
	for _, command := range []string{"", "infinite", "ponder", "depth 0", "nodes 0", "winc 100 binc 100", "movestogo 3"} {
		if params := parseSearchParams(audit12Fields(command)); !params.Infinite {
			t.Errorf("go %q has no limit and must search until stop", command)
		}
	}
}
