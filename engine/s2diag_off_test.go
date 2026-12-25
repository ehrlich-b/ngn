//go:build !ngn_s2_diag

package engine

import (
	"bytes"
	"testing"
	"unsafe"
)

func TestS2DiagDisabled(t *testing.T) {
	var diag s2Diag
	if size := unsafe.Sizeof(diag); size != 0 {
		t.Fatalf("untagged diagnostic size = %d, want 0", size)
	}
	var output bytes.Buffer
	diag.add(1, s2Entries, 1)
	diag.merge(&diag)
	diag.report(&output)
	if output.Len() != 0 {
		t.Fatalf("untagged diagnostic report = %q", &output)
	}
}
