package engine

import "testing"

var cacheProbeChecksum uint64

// BenchmarkCacheGet128MiB measures the complete direct probe, including result
// unpacking, over random buckets in a full-size table. Half the keys miss; hits
// are distributed equally over all four ways. Setup and validation are untimed.
// There is deliberately no prefetch: this isolates the synchronous Get cost.
func BenchmarkCacheGet128MiB(b *testing.B) {
	c := NewCache(128)
	stride := uint64(c.mask) + 1
	for bucket := uint64(0); bucket < stride; bucket++ {
		cluster := &c.clusters[bucket]
		for way := uint64(0); way < ttWays; way++ {
			cluster.keys[way] = bucket + way*stride
			cluster.payloads[way] = Pack(Move(17+way), -123, 12, Exact, 0, true)
		}
	}
	for _, bucket := range []uint64{0, stride - 1} {
		for way := uint64(0); way < 8; way++ {
			m, s, d, bound, hit, pv := c.Get(bucket + way*stride)
			if way < ttWays {
				if m != Move(17+way) || s != -123 || d != 12 || bound != Exact || !hit || !pv {
					b.Fatal("stored full key did not round trip")
				}
			} else if m != EmptyMove || s != 0 || d != 0 || bound != 0 || hit || pv {
				b.Fatal("absent full key returned a hit")
			}
		}
	}
	state := uint64(0x9e3779b97f4a7c15)
	var checksum uint64
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		state ^= state << 13
		state ^= state >> 7
		state ^= state << 17
		hash := state&uint64(c.mask) + (state>>32&7)*stride
		move, score, depth, bound, hit, pv := c.Get(hash)
		checksum += uint64(move) + uint64(uint16(score)) + uint64(depth) + uint64(bound)
		if hit && pv {
			checksum++
		}
	}
	b.StopTimer()
	cacheProbeChecksum = checksum
}
