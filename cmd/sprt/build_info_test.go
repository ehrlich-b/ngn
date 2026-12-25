package main

import (
	"bytes"
	"debug/buildinfo"
	"debug/elf"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

func TestEngineBuildDecision(t *testing.T) {
	for _, tc := range []struct {
		name, arch, level               string
		readErr                         error
		nonGo, timed, refused, override bool
		want                            string
	}{
		{name: "v1 refused", arch: "amd64", level: "v1", timed: true, refused: true, want: "GOAMD64=v1"},
		{name: "v1 override", arch: "amd64", level: "v1", timed: true, override: true, want: "proceeding with -allow-slow-build"},
		{name: "v3 allowed", arch: "amd64", level: "v3", timed: true, want: "GOAMD64=v3"},
		{name: "v4 allowed", arch: "amd64", level: "v4", timed: true, want: "GOAMD64=v4"},
		{name: "non-Go allowed", nonGo: true, timed: true, want: "treating as non-Go"},
		{name: "fixed nodes log v1", arch: "amd64", level: "v1", want: "GOAMD64=v1"},
		{name: "fixed depth log other arch", arch: "arm64", want: "GOARCH=arm64 GOAMD64="},
		{name: "wrong arch", arch: "arm64", level: "v3", timed: true, refused: true, want: "GOARCH=arm64"},
		{name: "missing level", arch: "amd64", timed: true, refused: true, want: "GOAMD64="},
		{name: "read error", readErr: os.ErrPermission, timed: true, refused: true, want: "permission denied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := &buildinfo.BuildInfo{Settings: []debug.BuildSetting{
				{Key: "GOARCH", Value: tc.arch},
				{Key: "GOAMD64", Value: tc.level},
			}}
			if tc.nonGo {
				info = nil
			}
			got, err := engineBuildDecision(info, tc.readErr, tc.timed, tc.override)
			if (err != nil) != tc.refused {
				t.Fatalf("got %q, err=%v, want refusal=%t", got, err, tc.refused)
			}
			if err != nil {
				got = err.Error()
			}
			if !strings.Contains(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEngineBuildRefusesMissingGoMetadata(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("fixture edits an ELF executable")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	image, err := elf.NewFile(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	metadata := image.Section(".go.buildinfo")
	if metadata == nil {
		t.Fatal("test executable is missing .go.buildinfo")
	}
	clear(data[metadata.Offset : metadata.Offset+metadata.FileSize])
	path := filepath.Join(t.TempDir(), "stripped-go")
	if err := os.WriteFile(path, data, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := buildinfo.ReadFile(path); err == nil || !strings.Contains(err.Error(), "not a Go executable") {
		t.Fatalf("stripped fixture unexpectedly readable as Go: %v", err)
	}
	if _, err := checkEngineBuild("new", path, true, false); err == nil || !strings.Contains(err.Error(), "Go runtime detected with missing Go build info") {
		t.Fatalf("timed check did not refuse the stripped Go engine: %v", err)
	}
}

func TestEngineBuildOverrideLogsUnverifiedWrapper(t *testing.T) {
	dir := t.TempDir()
	wrapper := filepath.Join(dir, "wrapper")
	if err := os.WriteFile(wrapper, []byte("#!/bin/sh\nexec ./engine\n"), 0700); err != nil {
		t.Fatal(err)
	}
	closeLog, err := openMatchLog(filepath.Join(dir, "games.pgn"))
	if err != nil {
		t.Fatal(err)
	}
	defer closeLog()

	if _, err := checkEngineBuild("new", wrapper, true, false); err == nil {
		t.Fatal("timed match accepted an unchecked wrapper")
	}
	if got, err := checkEngineBuild("new", wrapper, true, true); err != nil || got != wrapper {
		t.Fatalf("explicit override returned %q, %v", got, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "match.log"))
	if err != nil {
		t.Fatal(err)
	}
	if log := string(data); !strings.Contains(log, "new engine") || !strings.Contains(log, "WARNING:") || !strings.Contains(log, "proceeding with -allow-slow-build") {
		t.Fatalf("override missing from match.log: %s", log)
	}
}
