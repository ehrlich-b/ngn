package engine

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestNumericOptionReadbackUsesStoredValue(t *testing.T) {
	u := NewUCIEngine()
	var output bytes.Buffer
	for _, p := range TunableSearchParams {
		old := *p.Ptr
		for _, value := range []int{p.Min, p.Max, p.Max + 1} {
			u.handleCommand(fmt.Sprintf("setoption name %s value %d", p.Name, value), &output)
			output.Reset()
			u.handleCommand("getoption name "+p.Name, &output)
			want := fmt.Sprintf("info string option current: %s = %d", p.Name, min(value, p.Max))
			if !strings.Contains(output.String(), want) {
				t.Fatalf("%s: %q", p.Name, output.String())
			}
		}
		setTunableParam(p.Name, fmt.Sprint(old))
	}
}
