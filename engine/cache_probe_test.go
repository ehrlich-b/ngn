package engine

import (
	"math/rand"
	"testing"
)

func TestTTProbeMatchesLegacy(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode TTMode
	}{{"direct", TTDirect}, {"synchronized", TTSynchronized}} {
		t.Run(tc.name, func(t *testing.T) {
			c := newCacheWithMode(1, tc.mode)
			probes := 0
			check := func(hash uint64) {
				t.Helper()
				want := legacyTTProbe(c, hash)
				move, score, depth, bound, hit, pv := c.Get(hash)
				got := ttProbeFields{move, score, depth, bound, hit, pv}
				if got != want {
					t.Fatalf("probe %d, age %d, key %#016x: got %+v, want %+v", probes, c.age, hash, got, want)
				}
				probes++
			}

			stride := uint64(c.mask) + 1
			random := rand.New(rand.NewSource(7834))
			for _, bucket := range []uint64{0, stride / 2, stride - 1} {
				keys := [...]uint64{bucket, bucket + stride, bucket + 2*stride, bucket + 3*stride,
					bucket + 4*stride, bucket | 1<<63, bucket | 1<<62}
				c.Clear()
				check(keys[0])
				for generation := 0; generation < 270; generation++ {
					for range keys {
						key := keys[random.Intn(len(keys))]
						var move Move
						if random.Intn(3) != 0 {
							move = Move(random.Uint32())
						}
						c.Set(key, move, int16(random.Uint32()), int8(random.Uint32()),
							NodeType(random.Intn(3)+1), random.Intn(2) != 0)
						for _, probe := range keys {
							check(probe)
						}
					}
					c.AdvanceAge()
					for _, probe := range keys {
						check(probe)
					}
				}
			}

			// Seed duplicate keys to exercise first-match ordering for every
			// pair of ways, including an unoccupied match before an occupied one.
			for _, hash := range []uint64{0, 1 << 63} {
				for first := 0; first < ttWays; first++ {
					for later := first + 1; later < ttWays; later++ {
						c.Clear()
						cluster := &c.clusters[0]
						cluster.keys[first], cluster.payloads[first] = hash, Pack(5, -32768, 127, UpperBound, 255, true)
						cluster.keys[later], cluster.payloads[later] = hash, Pack(9, 32767, 0, LowerBound, 0, false)
						check(hash)
						cluster.payloads[first] &^= ttOccupied
						check(hash)
						cluster.payloads[later] &^= ttOccupied
						check(hash)
					}
				}
			}
			t.Logf("%d probes matched the legacy result", probes)
		})
	}
}

type ttProbeFields struct {
	move    Move
	score   int16
	depth   int8
	bound   NodeType
	hit, pv bool
}

func legacyTTProbe(c *Cache, hash uint64) ttProbeFields {
	cluster := &c.clusters[c.index(hash)]
	for way, data := range &cluster.payloads {
		if cluster.keys[way] == hash && data&ttOccupied != 0 {
			return ttProbeFields{Move(data >> 32 & ttMoveMask), int16(data), int8(data >> 16 & 127),
				NodeType(data >> 59 & 3), true, data&(1<<31) != 0}
		}
	}
	return ttProbeFields{}
}
