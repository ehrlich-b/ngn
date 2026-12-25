package engine

import (
	"strings"
	"testing"
)

// burnOption switches on the proposed fix for one lane 8b finding. A build without that option (the 0.6.0 base) keeps
// its old behaviour, so the test that follows fails there.
func burnOption(t *testing.T, name string) {
	t.Helper()
	for i := range TunableSearchParams {
		p := &TunableSearchParams[i]
		if strings.EqualFold(p.Name, name) {
			old := *p.Ptr
			t.Cleanup(func() { *p.Ptr = old })
			*p.Ptr = 1
			return
		}
	}
	t.Logf("this build has no option %s", name)
}
