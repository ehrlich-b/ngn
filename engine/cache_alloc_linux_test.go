//go:build linux

package engine

import (
	"runtime"
	"testing"
	"unsafe"
)

func TestTTAllocationAlignmentAndLifetime(t *testing.T) {
	if unsafe.Sizeof(ttCluster{}) != ttClusterBytes || unsafe.Offsetof(ttCluster{}.payloads) != 32 {
		t.Fatal("TT byte allocation no longer matches the cluster layout")
	}
	for _, megabytes := range []int{1, 2, 3, 5, 64, 256} {
		func() {
			c := NewCache(megabytes)
			want := RoundPowerOfTwo(megabytes * 1024 * 1024 / ttClusterBytes)
			if len(c.clusters) != want || cap(c.clusters) != want {
				t.Fatalf("Hash%d: len/cap %d/%d, want %d", megabytes, len(c.clusters), cap(c.clusters), want)
			}
			address := uintptr(unsafe.Pointer(&c.clusters[0]))
			if address%ttClusterBytes != 0 || (want*ttClusterBytes >= ttHugePageBytes && address%ttHugePageBytes != 0) {
				t.Fatalf("Hash%d: unaligned TT at %#x", megabytes, address)
			}
			for index, item := range c.clusters {
				if item != (ttCluster{}) {
					t.Fatalf("Hash%d: nonzero initial cluster %d", megabytes, index)
				}
			}
			first := ttCluster{keys: [ttWays]uint64{1}, payloads: [ttWays]uint64{2}}
			last := ttCluster{keys: [ttWays]uint64{3}, payloads: [ttWays]uint64{4}}
			c.clusters[0] = first
			c.clusters[len(c.clusters)-1] = last
			runtime.GC()
			if c.clusters[0] != (first) || c.clusters[len(c.clusters)-1] != (last) {
				t.Fatal("TT backing allocation did not survive GC")
			}
			c.Clear()
			if c.clusters[0] != (ttCluster{}) || c.clusters[len(c.clusters)-1] != (ttCluster{}) {
				t.Fatal("TT clear missed the allocation endpoints")
			}
		}()
	}
}
