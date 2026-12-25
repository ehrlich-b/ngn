//go:build amd64.v3 && !purego && !race

package engine

import "testing"

// Prints which kernels this processor selects, so a run on an emulated CPU can
// show that the path it claims to test was the one taken.
func TestAudit12PrintKernels(t *testing.T) {
	t.Logf("kernels: avx512=%t vnni=%t avx2=%t", ngnn16UseAVX512, ngnn7UseAVX512VNNI, ngnn7HasAVX2)
}
