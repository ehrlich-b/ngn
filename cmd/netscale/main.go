// Command netscale samples quiet positions from unannotated NGN campaign PGNs.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"os"
	"regexp"
	"strings"

	"github.com/ehrlich-b/ngn/engine"
)

const startFEN = "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1"

var moveNumber = regexp.MustCompile(`^\d+\.+`)

type sample struct {
	Games     int      `json:"games"`
	Eligible  int      `json:"eligible_plies"`
	Unique    int      `json:"unique_fens"`
	Positions []string `json:"positions"`
}

func matchSAN(pos *engine.Position, san string) (engine.Move, error) {
	// Prefilter by destination to avoid rendering SAN for every legal move.
	key := strings.TrimRight(san, "+#")
	target, _, _ := strings.Cut(key, "=")
	var match engine.Move
	for _, move := range engine.GenerateLegalMoves(pos) {
		if move.IsCastle() {
			if key != "O-O" && key != "O-O-O" {
				continue
			}
		} else if !strings.HasSuffix(target, move.Destination().Name()) {
			continue
		}
		if strings.TrimRight(engine.MoveToSAN(move, pos), "+#") != key {
			continue
		}
		if match != engine.EmptyMove {
			return engine.EmptyMove, fmt.Errorf("ambiguous SAN %q", san)
		}
		match = move
	}
	if match == engine.EmptyMove {
		return match, fmt.Errorf("no legal move matches %q", san)
	}
	return match, nil
}

func walkPGN(input io.Reader, visit func(*engine.Position, engine.Move)) (int, error) {
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	games := 0
	fen := startFEN
	var pos *engine.Position
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "[") {
			if pos != nil {
				return games, fmt.Errorf("game %d has no result marker", games+1)
			}
			if value, ok := strings.CutPrefix(line, `[FEN "`); ok {
				fen = strings.TrimSuffix(value, `"]`)
			}
			continue
		}
		for _, token := range strings.Fields(line) {
			san := moveNumber.ReplaceAllString(token, "")
			switch san {
			case "":
				continue
			case "1-0", "0-1", "1/2-1/2", "*":
				games++
				fen, pos = startFEN, nil
				continue
			}
			if pos == nil {
				var err error
				pos, err = engine.ParseFEN(fen)
				if err != nil {
					return games, fmt.Errorf("game %d setup: %w", games+1, err)
				}
			}
			move, err := matchSAN(pos, san)
			if err != nil {
				return games, fmt.Errorf("game %d: %w", games+1, err)
			}
			if _, _, _, legal := pos.GameMakeMove(move); !legal {
				return games, fmt.Errorf("game %d: illegal move %q", games+1, san)
			}
			visit(pos, move)
		}
	}
	if err := scanner.Err(); err != nil {
		return games, err
	}
	if pos != nil {
		return games, fmt.Errorf("game %d has no result marker", games+1)
	}
	return games, nil
}

func sampleQuiet(input io.Reader, size int, seed int64) (sample, error) {
	result := sample{Positions: make([]string, 0, size)}
	seen := make(map[string]struct{})
	random := rand.New(rand.NewSource(seed))
	games, err := walkPGN(input, func(pos *engine.Position, last engine.Move) {
		if pos.IsInCheck() || last.IsCapture() || last.IsEnPassant() {
			return
		}
		result.Eligible++
		fen := engine.GenerateFEN(pos)
		if _, ok := seen[fen]; ok {
			return
		}
		seen[fen] = struct{}{}
		if len(result.Positions) < size {
			result.Positions = append(result.Positions, fen)
		} else if index := random.Intn(len(seen)); index < size {
			result.Positions[index] = fen
		}
	})
	if err != nil {
		return sample{}, err
	}
	if len(result.Positions) != size {
		return sample{}, fmt.Errorf("only %d unique quiet FENs for a sample of %d", len(seen), size)
	}
	result.Games, result.Unique = games, len(seen)
	random.Shuffle(size, func(i, j int) {
		result.Positions[i], result.Positions[j] = result.Positions[j], result.Positions[i]
	})
	return result, nil
}

func main() {
	size := flag.Int("size", 50000, "number of unique quiet FENs")
	seed := flag.Int64("seed", 20261124, "sampling seed")
	flag.Parse()
	if flag.NArg() != 1 || *size < 1 {
		fmt.Fprintln(os.Stderr, "usage: netscale [-size N] [-seed N] unannotated.pgn")
		os.Exit(2)
	}
	if err := run(flag.Arg(0), *size, *seed); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(path string, size int, seed int64) error {
	input, err := os.Open(path)
	if err != nil {
		return err
	}
	defer input.Close()
	result, err := sampleQuiet(input, size, seed)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
