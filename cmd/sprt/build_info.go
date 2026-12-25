package main

import (
	"bytes"
	"debug/buildinfo"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func matchDir(pgnPath string) string {
	return filepath.Dir(pgnPath)
}

// openMatchLog also supports callers already redirecting output to match.log.
// Reuse their descriptor so the two writers cannot overwrite each other's logs.
func openMatchLog(pgnPath string) (func(), error) {
	file, err := os.OpenFile(filepath.Join(matchDir(pgnPath), "match.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if pgnInfo, err := os.Stat(pgnPath); err == nil && os.SameFile(info, pgnInfo) {
		file.Close()
		return nil, fmt.Errorf("-pgn must have a different path from match.log")
	}
	previous := log.Writer()
	for _, out := range []*os.File{os.Stderr, os.Stdout} {
		if outInfo, err := out.Stat(); err == nil && os.SameFile(info, outInfo) {
			file.Close()
			log.SetOutput(out)
			return func() { log.SetOutput(previous) }, nil
		}
	}
	log.SetOutput(io.MultiWriter(file, previous))
	return func() {
		log.SetOutput(previous)
		file.Close()
	}, nil
}

func checkEngineBuild(side, path string, timed, allowSlow bool) (string, error) {
	// Pass the exact checked path to exec.Command, including for bare filenames
	// that would otherwise launch a different binary on PATH.
	path, err := filepath.Abs(path)
	if err != nil {
		log.Printf("%s engine: %v", side, err)
		return "", err
	}
	file, err := os.Stat(path)
	if err == nil && !file.Mode().IsRegular() {
		err = fmt.Errorf("not a regular file")
	}
	if err != nil {
		log.Printf("%s engine (%s): %v", side, path, err)
		return "", err
	}

	info, err := readEngineBuild(path)
	description, err := engineBuildDecision(info, err, timed, allowSlow)
	switch {
	case err == nil:
		log.Printf("%s engine (%s): %s", side, path, description)
	default:
		log.Printf("%s engine (%s): %v; use -allow-slow-build to override", side, path, err)
	}
	return path, err
}

func readEngineBuild(path string) (*buildinfo.BuildInfo, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	info, err := buildinfo.Read(file)
	// debug/buildinfo uses this unexported error for native binaries with
	// missing Go metadata, including Go binaries with that metadata stripped.
	if err == nil || err.Error() != "not a Go executable" {
		return info, err
	}
	goRuntime, err := hasGoRuntime(file)
	if err != nil {
		return nil, fmt.Errorf("checking for Go runtime: %w", err)
	}
	if goRuntime {
		return nil, fmt.Errorf("Go runtime detected with missing Go build info")
	}
	return nil, nil
}

func hasGoRuntime(r io.Reader) (bool, error) {
	// The Go runtime retains these function names in its PC/line table even
	// when build metadata and symbol tables are stripped.
	const mainName, exitName = "\x00runtime.main\x00", "\x00runtime.goexit\x00"
	const overlap = max(len(mainName), len(exitName)) - 1
	var buf [32 * 1024]byte
	var foundMain, foundExit bool
	kept := 0
	for {
		n, err := io.ReadFull(r, buf[kept:])
		data := buf[:kept+n]
		foundMain = foundMain || bytes.Contains(data, []byte(mainName))
		foundExit = foundExit || bytes.Contains(data, []byte(exitName))
		if foundMain && foundExit {
			return true, nil
		}
		switch err {
		case io.EOF, io.ErrUnexpectedEOF:
			return false, nil
		case nil:
			kept = copy(buf[:], data[len(data)-overlap:])
		default:
			return false, err
		}
	}
}

func engineBuildDecision(info *buildinfo.BuildInfo, readErr error, timed, allowSlow bool) (string, error) {
	description, err := inspectBuild(info, readErr, timed)
	switch {
	case err == nil:
		return description, nil
	case !timed:
		return err.Error(), nil
	case allowSlow:
		return fmt.Sprintf("WARNING: %v; proceeding with -allow-slow-build", err), nil
	default:
		return "", err
	}
}

func inspectBuild(info *buildinfo.BuildInfo, readErr error, timed bool) (string, error) {
	if readErr != nil {
		return "", readErr
	}
	if info == nil {
		return "no Go build info or runtime markers found (treating as non-Go)", nil
	}

	var arch, amd64 string
	for _, setting := range info.Settings {
		switch setting.Key {
		case "GOARCH":
			arch = setting.Value
		case "GOAMD64":
			amd64 = setting.Value
		}
	}
	description := fmt.Sprintf("GOARCH=%s GOAMD64=%s", arch, amd64)
	levelText, hasPrefix := strings.CutPrefix(amd64, "v")
	level, err := strconv.Atoi(levelText)
	if timed && (arch != "amd64" || !hasPrefix || err != nil || level < 3 || strconv.Itoa(level) != levelText) {
		return "", fmt.Errorf("%s; timed games require GOARCH=amd64 and GOAMD64=v3 or higher", description)
	}
	return description, nil
}
