package engine

import (
	"strings"
	"testing"
)

// The halfmove clock is clamped so that it cannot wrap: a position the count has
// drawn scores 0, and a mate already on the board is still a mate.
func TestAudit12HalfmoveClockScores(t *testing.T) {
	for _, clock := range []string{"100", "254", "255", "300"} {
		for _, c := range []struct{ fen, want string }{
			{"4k3/8/8/8/8/8/3R4/4K3 w - - " + clock + " 80", "score cp 0 "},
			{"R5k1/5ppp/8/8/8/8/8/6K1 b - - " + clock + " 80", "score mate "},
		} {
			e := NewUCIEngine()
			w := &audit12Writer{}
			audit12Do(t, e, w, "position fen "+c.fen)
			audit12Do(t, e, w, "go depth 8")
			audit12Idle(t, e)
			lines := strings.Split(strings.TrimSpace(w.String()), "\n")
			last := ""
			for _, line := range lines {
				if strings.Contains(line, " score ") {
					last = line + " "
				}
			}
			mated := strings.HasPrefix(c.want, "score mate") && strings.Contains(w.String(), "bestmove (none)")
			if !strings.Contains(last, c.want) && !(mated && last == "") {
				t.Errorf("fen %s: want %q, got:\n%s", c.fen, c.want, w.String())
			}
		}
	}
}
