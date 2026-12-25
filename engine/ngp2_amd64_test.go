//go:build amd64 && !purego && !race

package engine

func ngp2FixtureHasAVX2() bool { return ngnn7HasAVX2 }
