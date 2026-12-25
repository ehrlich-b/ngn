package engine

import "testing"

func TestV2BundleDefaults(t *testing.T) {
	want := map[string]int{
		"V2_LmrDepthHist": 8192,
		"V2_FullLMRDepth": 1,
		"V2_PostGapLMR":   512,
		"V2_WinDistLMR":   512,
		"V2_CorrContPair": 256,
		"V2_NoisySEELmr":  1,
	}
	for _, param := range TunableSearchParams {
		value, ok := want[param.Name]
		if !ok {
			continue
		}
		if param.Def != value {
			t.Errorf("%s registered default = %d, want %d", param.Name, param.Def, value)
		}
		if got := *param.Ptr; got != value {
			t.Errorf("%s starting value = %d, want %d", param.Name, got, value)
		}
		delete(want, param.Name)
	}
	for name := range want {
		t.Errorf("%s is missing from the tunable registry", name)
	}
}
