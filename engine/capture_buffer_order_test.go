package engine

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"testing"
)

func TestCaptureBufferMatchesBaseOrder(t *testing.T) {
	// Produced by running this test with the capture generator at 35599dc4.
	// Hash counts and packed moves, in order, for every tested buffer size.
	const baseline = "3b51dbd24d886af52fff46aa41f020e81e4fee1cab575cb3af20aed078383b89"
	hash := sha256.New()
	var word [4]byte
	var moves [256]Move
	positions, lists := 0, 0
	visitCaptureTestPositions(t, func(pos *Position) {
		positions++
		full := GenerateCapturesIntoBuffer(pos, moves[:])
		for capacity := 0; capacity <= full+1; capacity++ {
			lists++
			n := GenerateCapturesIntoBuffer(pos, moves[:capacity])
			binary.LittleEndian.PutUint32(word[:], uint32(n))
			hash.Write(word[:])
			for _, move := range moves[:n] {
				binary.LittleEndian.PutUint32(word[:], uint32(move))
				hash.Write(word[:])
			}
		}
	})
	got := fmt.Sprintf("%x", hash.Sum(nil))
	t.Logf("%d positions, %d capture lists, SHA-256 %s", positions, lists, got)
	if got != baseline {
		t.Fatalf("capture lists differ from 35599dc4 (SHA-256 %s)", baseline)
	}
}
