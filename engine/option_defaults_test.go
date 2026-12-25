package engine

import (
	"strings"
	"testing"
)

func TestAcceptedOptionDefaultsApplied(t *testing.T) {
	for _, p := range TunableSearchParams {
		if value, ok := acceptedOptionDefaults[p.Name]; ok {
			if value != 1 || p.Def != value || *p.Ptr != value {
				t.Fatalf("%s: accepted default not applied: %+v", p.Name, p)
			}
		}
	}
	if newUCITimeManager().scoreTime.enabled != (acceptedOptionDefaults["W2ScoreTime"] == 1) {
		t.Fatal("accepted score-time default not applied to UCI time manager")
	}
}

func TestCandidateProfileValidationIsAtomic(t *testing.T) {
	var margin *TunableParam
	for i := range TunableSearchParams {
		if TunableSearchParams[i].Name == "FutilityMargin" {
			margin = &TunableSearchParams[i]
			break
		}
	}
	if margin == nil {
		t.Fatal("missing FutilityMargin")
	}
	beforeDefault, beforeValue := margin.Def, *margin.Ptr
	t.Cleanup(func() { margin.Def, *margin.Ptr = beforeDefault, beforeValue })

	for _, invalid := range []string{"futilitymargin=100", "Hash=128", "LMRDivisor=0", "AspInit=abc"} {
		if err := applyCandidateDefaults("FutilityMargin=98\n" + invalid); err == nil {
			t.Errorf("accepted invalid entry %q", invalid)
		}
		if margin.Def != beforeDefault || *margin.Ptr != beforeValue {
			t.Fatal("invalid profile changed the defaults")
		}
	}
	if err := applyCandidateDefaults("# Search options\r\n futilitymargin = 98 \r\n"); err != nil {
		t.Fatal(err)
	}
	if margin.Def != 98 || *margin.Ptr != 98 {
		t.Fatal("profile did not update both advertised and effective values")
	}
}

// Historical node fixtures record the original all-off search configuration.
// Restore the caller's defaults so other tests still exercise accepted options.
func originalSearchOptions(t *testing.T) {
	t.Helper()
	originalSearchFixOptions(t)
	saved := make(map[*int]int)
	for _, p := range TunableSearchParams {
		if strings.HasPrefix(p.Name, "T1104") || strings.HasPrefix(p.Name, "W2") {
			saved[p.Ptr] = *p.Ptr
			*p.Ptr = 0
			if p.Name == "W2MaterialBase" || p.Name == "W2MaterialDivisor" {
				*p.Ptr = p.Def
			}
		}
	}
	t.Cleanup(func() {
		for ptr, value := range saved {
			*ptr = value
		}
	})
}

func originalSearchFixOptions(t *testing.T) {
	t.Helper()
	for _, option := range []*int{&NodeCountOnce, &LateExt, &CheckExtSEE, &CastleOrder, &ProbCutV2, &QEvasionOrder, &FailSoft,
		&CorrBoundGuard, &NNUERule50, &EvalStackRaw, &TTRule50Guard, &QPVTTCut, &QNoStalemate, &RepSnapshot} {
		setSearchOptionForTest(t, option, 0)
	}
}

func setSearchOptionForTest(t *testing.T, option *int, value int) {
	t.Helper()
	previous := *option
	*option = value
	t.Cleanup(func() { *option = previous })
}
