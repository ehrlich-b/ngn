package engine

import "testing"

// setOption turns a 0/1 search option on for one test. A build without the option ignores it, so the same test shows
// the bug there.
func setOption(t *testing.T, name string) {
	t.Helper()
	setTunableParam(name, "1")
	t.Cleanup(func() { setTunableParam(name, "0") })
}
