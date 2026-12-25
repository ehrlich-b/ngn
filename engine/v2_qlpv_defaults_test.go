package engine

import "testing"

func TestV2QLPVDefaults(t *testing.T) {
	for name, value := range map[string]int{
		"V2_QLateCaptureLimit": v2QLateCaptureLimit,
		"V2_IIRPVDepth":        v2IIRPVDepth,
	} {
		t.Run(name, func(t *testing.T) {
			if value != 2 {
				t.Errorf("initial value = %d, want 2", value)
			}
			for _, param := range TunableSearchParams {
				if param.Name == name {
					if param.Def != 2 {
						t.Errorf("table default = %d, want 2", param.Def)
					}
					return
				}
			}
			t.Error("missing tunable")
		})
	}
}
