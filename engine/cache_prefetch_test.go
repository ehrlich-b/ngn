package engine

import "testing"

func TestTTPrefetchPreservesRecords(t *testing.T) {
	for _, mode := range []TTMode{TTDirect, TTSynchronized} {
		c := newCacheWithMode(1, mode)
		// Include the first and last cluster, a zero full key and collisions.
		for _, hash := range []uint64{0, ^uint64(0), uint64(c.mask), uint64(c.mask) + 1} {
			c.prefetch(hash)
			if _, _, _, _, hit, _ := c.Get(hash); hit {
				t.Fatal("prefetch populated an empty record")
			}
			c.Set(hash, EmptyMove, -123, 17, Exact, true)
			c.prefetch(hash)
			m, score, depth, bound, hit, pv := c.Get(hash)
			if m != EmptyMove || score != -123 || depth != 17 || bound != Exact || !hit || !pv {
				t.Fatal("prefetch changed a full-key record")
			}
			c.Clear()
		}
	}
}

func TestTTProbeMatchesOrderedRecordScan(t *testing.T) {
	for _, mode := range []TTMode{TTDirect, TTSynchronized} {
		c := newCacheWithMode(1, mode)
		stride := uint64(c.mask) + 1
		for bucket := range c.clusters {
			cluster := &c.clusters[bucket]
			for way := uint(0); way < ttWays; way++ {
				hash := uint64(bucket) + uint64(way)*stride
				// Keep an unoccupied zero-key slot ahead of an occupied zero
				// key to exercise the full-key/occupied ordering explicitly.
				if bucket == 0 && way == 1 {
					hash = 0
				}
				data := Pack(Move(way*17), int16(bucket*ttWays), int8(way), NodeType(way%3+1), uint16(way), way%2 == 0)
				if int(way) == bucket%ttWays {
					data = 0
				}
				cluster.keys[way], cluster.payloads[way] = hash, data
			}
			for probe := uint64(0); probe <= ttWays; probe++ {
				hash := uint64(bucket) + probe*stride
				var want uint64
				for way := uint(0); way < ttWays; way++ {
					data := cluster.payloads[way]
					if data&ttOccupied != 0 && cluster.keys[way] == hash {
						want = data
						break
					}
				}
				wm, ws, wd, wb, wh, wp := ttProbeResult(want)
				gm, gs, gd, gb, gh, gp := c.Get(hash)
				if gm != wm || gs != ws || gd != wd || gb != wb || gh != wh || gp != wp {
					t.Fatalf("mode %d cluster %d probe %d differs from ordered scan", mode, bucket, probe)
				}
			}
		}
	}
}

func TestV2PrefetchChildPreservesEntries(t *testing.T) {
	var s v2State
	tt := NewCache(1)
	for _, key := range []uint64{0, 1<<v2EvalCacheBits - 1, ^uint64(0)} {
		eval := &s.evalCache[key&(1<<v2EvalCacheBits-1)]
		want := v2EvalEntry{key: key, eval: -42, positional: 19}
		*eval = want
		tt.Set(key, 0, 17, 10, Exact, true)
		s.prefetchChild(tt, key)
		_, score, depth, bound, hit, pv := tt.Get(key)
		if *eval != want || score != 17 || depth != 10 || bound != Exact || !hit || !pv {
			t.Fatalf("prefetch changed cache entries at key %#x", key)
		}
	}
}
