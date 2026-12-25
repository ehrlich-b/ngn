package engine

import (
	"math/rand"
	"testing"
)

// seeGeReference is the exchange test as it was before the incremental attacker set. After each recapture, gain is the material balance for the mover.
func seeGeReference(pos *Position, move Move, threshold int) bool {
	if move.IsCastle() {
		return threshold <= 0
	}

	gain := seeThresholdWeights[move.CapturedPiece()]
	mover := move.MovingPiece()
	pieceOnSquare := seeThresholdWeights[mover]
	if promotion := move.PromoType(); promotion != NoType {
		pieceOnSquare = seeThresholdWeights[GetPiece(promotion, mover.Color()).lowNibble()]
		gain += pieceOnSquare - seeThresholdWeights[WhitePawn]
	}
	// The opponent can decline the first recapture, and the mover can
	// decline the following one even if the opponent takes the piece.
	if gain < threshold {
		return false
	}
	nextGain := gain - pieceOnSquare
	if nextGain >= threshold {
		return true
	}

	target := move.Destination()
	board := &pos.Board
	white, black := board.WhiteOccupancy(), board.BlackOccupancy()
	occupied := (white | black) &^ SquareMask[move.Source()]
	if move.IsEnPassant() {
		captured := int(target) - 8
		if mover.Color() == Black {
			captured = int(target) + 8
		}
		occupied &^= SquareMask[captured]
	}
	occupied |= SquareMask[target]
	nonSlider := seeNonSliderAttackers(pos, target)

	queen := board.pieces[WhiteQueen] | board.pieces[BlackQueen]
	diagonal := queen | board.pieces[WhiteBishop] | board.pieces[BlackBishop]
	straight := queen | board.pieces[WhiteRook] | board.pieces[BlackRook]
	color := mover.Color().Other()
	meets := true
	// Keep the original 32-entry limit, attacker ordering and king weights.
	for depth := 1; depth < 32; depth++ {
		attackers := (nonSlider |
			diagonal&seeGetBishopAttacks(target, occupied) |
			straight&seeGetRookAttacks(target, occupied)) & occupied
		side := white
		if color == Black {
			side = black
		}
		attackers &= side
		if attackers == 0 {
			break
		}
		square, piece := findLeastValuableAttacker(pos, attackers, color)
		if square == NoSquare {
			break
		}

		// Until the outcomes agree, the side to recapture prefers doing
		// so. If both stopping and the next recapture yield the same
		// answer, one side can secure that answer without another lookup.
		meets = !meets
		gain = nextGain
		pieceOnSquare = seeThresholdWeights[piece]
		if meets {
			nextGain = gain - pieceOnSquare
		} else {
			nextGain = gain + pieceOnSquare
		}
		if (nextGain >= threshold) == meets {
			return meets
		}
		occupied &^= SquareMask[square]
		color = color.Other()
	}
	return meets
}

func TestV2SEEMatchesLegacy(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	positions, checks := 0, 0
	v2RandomWalk(t, rng, 12000, func(pos *Position, _ Move) {
		var buffer [256]Move
		n := GenerateMovesIntoBuffer(pos, buffer[:])
		for _, m := range buffer[:n] {
			thresholds := [6]int{-2000, 2000, 0, 1, rng.Intn(4001) - 2000, rng.Intn(1201) - 600}
			for _, threshold := range thresholds {
				if got, want := seeGe(pos, m, threshold), seeGeReference(pos, m, threshold); got != want {
					t.Fatalf("position %d move %v threshold %d: got %v, want %v", positions, m, threshold, got, want)
				}
				checks++
			}
		}
		positions++
	})
	t.Logf("%d positions, %d exchange tests", positions, checks)
}
