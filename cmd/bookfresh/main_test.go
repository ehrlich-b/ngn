package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ehrlich-b/ngn/engine"
)

func TestBoardKey(t *testing.T) {
	tests := []struct {
		name, a, b string
		equal      bool
	}{
		{"clocks", "4k3/8/8/8/8/8/8/4K3 w - - 0 1", "4k3/8/8/8/8/8/8/4K3 w - - 42 24", true},
		{"pieces", "4k3/8/8/8/8/8/8/4K3 w - - 0 1", "4k3/8/8/8/8/8/8/4K2R w - - 0 1", false},
		{"side", "4k3/8/8/8/8/8/8/4K3 w - - 0 1", "4k3/8/8/8/8/8/8/4K3 b - - 0 1", false},
		{"castling", "4k3/8/8/8/8/8/8/4K2R w K - 0 1", "4k3/8/8/8/8/8/8/4K2R w - - 0 1", false},
		{"legal en passant", "4k3/8/8/3pP3/8/8/8/4K3 w - d6 0 1", "4k3/8/8/3pP3/8/8/8/4K3 w - - 0 1", false},
		{"pinned en passant", "k3r3/8/8/3pP3/8/8/8/4K3 w - d6 0 1", "k3r3/8/8/3pP3/8/8/8/4K3 w - - 0 1", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a, err := engine.ParseFEN(tc.a)
			if err != nil {
				t.Fatal(err)
			}
			b, err := engine.ParseFEN(tc.b)
			if err != nil {
				t.Fatal(err)
			}
			if (boardKey(a) == boardKey(b)) != tc.equal {
				t.Fatalf("key equality = %v, want %v", !tc.equal, tc.equal)
			}
		})
	}
}

func TestGenerateAndVerifyBooks(t *testing.T) {
	base := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		path := filepath.Join(base, name)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	used := write("used.txt", "g1f3 g8f6 g2g3 g7g6\n")
	lines := []string{
		"g2g3 g7g6 g1f3 g8f6 d2d4", // Screened transposition at a prefix.
		"d2d4 d7d5 c2c4",           // A5.
		"d2d4 d7d5",                // Its final is a prefix of A5.
		"d2d4 d7d5 c2c4 e7e6",      // Its prefix is the A5 final.
		"c2c4 d7d5 d2d4",           // Transposes into the A5 final.
		"e2e4 e7e5 g1f3",           // A7.
		"e2e4 c7c5 g1f3",           // A7, sharing an intermediate with the previous line.
	}
	src := write("source.txt", strings.Join(lines, "\n")+"\n")
	out := filepath.Join(base, "books")
	counts := [2]int{1, 2}
	if err := run(src, out, []string{used}, counts, false); err != nil {
		t.Fatal(err)
	}
	if err := run("", out, []string{used}, counts, true); err != nil {
		t.Fatal(err)
	}
	want := [][]string{lines[1:2], lines[5:]}
	for i, name := range bookNames {
		data, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		got := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
		if !reflect.DeepEqual(got, want[i]) {
			t.Fatalf("%s = %v, want %v", name, got, want[i])
		}
	}

	a7 := filepath.Join(out, bookNames[1])
	for _, bad := range []struct{ line, message string }{
		{lines[0], "screened final board"},
		{lines[2], "intersects final board"},
		{lines[3], "intersects final board"},
		{lines[4], "share final board"},
		{"e2e5", "illegal UCI move"},
	} {
		if err := os.WriteFile(a7, []byte(bad.line+"\n"+lines[6]+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := run("", out, []string{used}, counts, true); err == nil || !strings.Contains(err.Error(), bad.message) {
			t.Fatalf("verify %q: got %v, want %q", bad.line, err, bad.message)
		}
	}
}
