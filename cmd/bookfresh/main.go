// Command bookfresh selects opening lines that avoid previously screened positions.
package main

import (
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ehrlich-b/ngn/engine"
	"github.com/ehrlich-b/ngn/internal/uci"
)

var bookNames = [2]string{"a5.txt", "a7.txt"}

type opening struct {
	text   string
	row    int
	boards []string
}

func (o opening) final() string {
	return o.boards[len(o.boards)-1]
}

type fileInfo struct {
	Path   string `json:"path"`
	Rows   int    `json:"rows"`
	SHA256 string `json:"sha256"`
}

type manifest struct {
	Source             fileInfo    `json:"source"`
	Used               []fileInfo  `json:"used"`
	UsedFinalBoards    int         `json:"used_final_boards"`
	UsedBoardConflicts int         `json:"used_board_conflicts"`
	NewBoardConflicts  int         `json:"new_board_conflicts"`
	Unused             int         `json:"unused"`
	Books              [2]fileInfo `json:"books"`
}

func main() {
	log.SetFlags(0)
	source := flag.String("source", "", "candidate opening file (generation only)")
	out := flag.String("out", "", "new output directory, or existing directory with -verify")
	a5 := flag.Int("a5-count", 1000, "number of A5 openings")
	a7 := flag.Int("a7-count", 2000, "number of A7 openings")
	verify := flag.Bool("verify", false, "replay and parse existing output without writing files")
	var used []string
	flag.Func("used", "previously screened opening file (repeatable)", func(path string) error {
		used = append(used, path)
		return nil
	})
	flag.Parse()

	if flag.NArg() != 0 || len(used) == 0 || *out == "" || *a5 <= 0 || *a7 <= 0 {
		flag.Usage()
		os.Exit(2)
	}
	if (*verify && *source != "") || (!*verify && *source == "") {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*source, *out, used, [2]int{*a5, *a7}, *verify); err != nil {
		log.Fatal(err)
	}
}

func run(source, out string, used []string, counts [2]int, verify bool) error {
	screened := make(map[string]bool)
	var report manifest
	for _, path := range used {
		lines, info, err := readBook(path)
		if err != nil {
			return err
		}
		report.Used = append(report.Used, info)
		for _, line := range lines {
			screened[line.final()] = true
		}
	}
	report.UsedFinalBoards = len(screened)
	if verify {
		return verifyBooks(out, counts, screened)
	}

	candidates, info, err := readBook(source)
	if err != nil {
		return err
	}
	report.Source = info
	books := selectBooks(candidates, screened, counts, &report)
	for i, book := range books {
		if len(book) != counts[i] {
			return fmt.Errorf("%s: selected %d/%d openings from %d candidates (%d screened conflicts, %d new conflicts)",
				bookNames[i], len(book), counts[i], len(candidates), report.UsedBoardConflicts, report.NewBoardConflicts)
		}
	}

	if err := os.Mkdir(out, 0o755); err != nil {
		return err
	}
	for i, book := range books {
		var text strings.Builder
		for _, line := range book {
			text.WriteString(line.text)
			text.WriteByte('\n')
		}
		raw := []byte(text.String())
		report.Books[i] = describe(bookNames[i], raw, len(book))
		if err := os.WriteFile(filepath.Join(out, bookNames[i]), raw, 0o644); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, "manifest.json"), append(data, '\n'), 0o644)
}

func readBook(path string) ([]opening, fileInfo, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fileInfo{}, err
	}
	var book []opening
	for index, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		boards, err := replay(line)
		if err != nil {
			return nil, fileInfo{}, fmt.Errorf("%s:%d: %w", path, index+1, err)
		}
		book = append(book, opening{text: line, row: index + 1, boards: boards})
	}
	if len(book) == 0 {
		return nil, fileInfo{}, fmt.Errorf("%s: empty opening book", path)
	}
	return book, describe(path, raw, len(book)), nil
}

func describe(path string, raw []byte, rows int) fileInfo {
	return fileInfo{Path: path, Rows: rows, SHA256: fmt.Sprintf("%x", sha256.Sum256(raw))}
}

func replay(line string) ([]string, error) {
	if strings.Contains(line, "/") {
		pos, err := engine.ParseFEN(line)
		if err != nil {
			return nil, err
		}
		return []string{boardKey(pos)}, nil
	}
	pos, err := engine.ParseFEN(uci.StartFEN)
	if err != nil {
		return nil, err
	}
	boards := []string{boardKey(pos)}
	for _, token := range strings.Fields(line) {
		move, err := engine.ParseUCIMove(pos, token)
		if err != nil {
			return nil, err
		}
		if _, _, _, legal := pos.GameMakeMove(move); !legal {
			return nil, fmt.Errorf("illegal move %s", token)
		}
		boards = append(boards, boardKey(pos))
	}
	return boards, nil
}

func boardKey(pos *engine.Position) string {
	fields := strings.Fields(engine.GenerateFEN(pos))[:4]
	if pos.EnPassant != engine.NoSquare && !slices.ContainsFunc(engine.GenerateLegalMoves(pos), engine.Move.IsEnPassant) {
		fields[3] = "-"
	}
	return strings.Join(fields, " ")
}

func selectBooks(candidates []opening, screened map[string]bool, counts [2]int, report *manifest) [2][]opening {
	var books [2][]opening
	finals := make(map[string]bool)
	paths := make(map[string]bool)
	book := 0
	for _, line := range candidates {
		switch {
		case slices.ContainsFunc(line.boards, func(board string) bool { return screened[board] }):
			report.UsedBoardConflicts++
		case paths[line.final()] || slices.ContainsFunc(line.boards, func(board string) bool { return finals[board] }):
			report.NewBoardConflicts++
		case book == len(books):
			report.Unused++
		default:
			// Compare each final board against the full paths in both directions.
			// Lines can share intermediate positions, including the starting board.
			for _, board := range line.boards {
				paths[board] = true
			}
			finals[line.final()] = true
			books[book] = append(books[book], line)
			if len(books[book]) == counts[book] {
				book++
			}
		}
	}
	return books
}

func verifyBooks(dir string, counts [2]int, screened map[string]bool) error {
	var books [2][]opening
	finals := make(map[string]string)
	for i, name := range bookNames {
		path := filepath.Join(dir, name)
		lines, info, err := readBook(path)
		if err != nil {
			return err
		}
		parsed, err := uci.LoadOpenings(path) // This is the parser used by cmd/sprt.
		if err != nil {
			return err
		}
		if len(lines) != counts[i] || len(lines) != len(parsed) {
			return fmt.Errorf("%s: wanted %d openings, replayed %d, SPRT loaded %d", path, counts[i], len(lines), len(parsed))
		}
		for j, line := range lines {
			// SPRT returns each FEN as one field and each move as a separate field.
			want := strings.Fields(line.text)
			if strings.Contains(line.text, "/") {
				want = []string{line.text}
			}
			if !slices.Equal(parsed[j], want) {
				return fmt.Errorf("%s:%d: SPRT parsed different opening text", path, line.row)
			}
			label := fmt.Sprintf("%s:%d", name, line.row)
			if other := finals[line.final()]; other != "" {
				return fmt.Errorf("%s and %s share final board %s", other, label, line.final())
			}
			finals[line.final()] = label
		}
		fmt.Printf("%s: replayed and loaded %d rows with SPRT, SHA-256 %s\n", name, info.Rows, info.SHA256)
		books[i] = lines
	}
	for i, book := range books {
		for _, line := range book {
			label := fmt.Sprintf("%s:%d", bookNames[i], line.row)
			for ply, board := range line.boards {
				if screened[board] {
					return fmt.Errorf("%s board %d intersects a screened final board: %s", label, ply, board)
				}
				if other := finals[board]; other != "" && other != label {
					return fmt.Errorf("%s board %d intersects final board of %s: %s", label, ply, other, board)
				}
			}
		}
	}
	fmt.Printf("Checked every replayed board against %d screened and %d distinct new final boards\n", len(screened), len(finals))
	return nil
}
