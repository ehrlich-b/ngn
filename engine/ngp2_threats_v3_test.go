//go:build amd64 && !amd64.v3 && !purego && !race

package engine

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The list builder's vector code is only compiled with GOAMD64=v3. A plain
// go test would pass without it, so this test runs its tests in a v3 build.
func TestThreatKernelsInV3Build(t *testing.T) {
	if !ngnn7HasAVX2 {
		t.Skip("needs AVX2")
	}
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("needs the go command")
	}
	cmd := exec.Command(goTool, "test", "-short", "-count=1", "-v",
		"-run", "^(TestThreatDelta256|TestThreatDelta512|TestNGP2MovePSQTMatchesGo)$", ".")
	cmd.Env = append(os.Environ(), "GOAMD64=v3")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, name := range []string{"TestThreatDelta256", "TestNGP2MovePSQTMatchesGo"} {
		if !strings.Contains(string(out), "--- PASS: "+name+" ") {
			t.Fatalf("%s did not run\n%s", name, out)
		}
	}
	t.Logf("%s", out)
}
