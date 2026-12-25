package engine

import (
	"math/rand"
	"testing"
)

// Along random games, a move from any earlier position is accepted exactly when the generator produces it.
func TestV2TTMovePlayableMatchesGenerator(t *testing.T) {
	setOption(t, "V2_TTSpecial")
	r := rand.New(rand.NewSource(1))
	accepted, special := 0, 0
	for game := 0; game < 12; game++ {
		pos := newUCIStartingPosition()
		seen := map[Move]bool{}
		for ply := 0; ply < 160; ply++ {
			generated := map[Move]bool{}
			for _, m := range GenerateMoves(pos) {
				generated[m], seen[m] = true, true
			}
			for m := range seen {
				if got := v2TTMovePlayable(pos, m); got != generated[m] {
					t.Fatalf("%s: %s playable=%t, generated=%t", GenerateFEN(pos), m.ToString(), got, generated[m])
				}
				if generated[m] {
					accepted++
					special += b2i(!moveIsPseudoLegal(pos, m))
				}
			}
			legal := GenerateLegalMoves(pos)
			if len(legal) == 0 {
				break
			}
			pos.GameMakeMove(legal[r.Intn(len(legal))])
		}
	}
	if accepted == 0 || special == 0 {
		t.Fatalf("no coverage: %d accepted, %d special", accepted, special)
	}
}
