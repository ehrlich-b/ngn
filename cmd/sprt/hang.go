package main

import (
	"fmt"
	"log"
	"path/filepath"

	"github.com/ehrlich-b/ngn/internal/uci"
)

func reportMoveHang(dir string, game spec, eng *uci.Engine, move uci.MoveTimeout) {
	side := "base"
	if move.NewToMove {
		side = "new"
	}
	gameNumber := 2*game.pairID + 1
	if !game.newIsWhite {
		gameNumber++
	}
	path := filepath.Join(dir, fmt.Sprintf("hang-G%d-%s.txt", gameNumber, side))
	log.Printf("engine hang: side=%s game=%d opening=%q moves=%v white_ms=%d black_ms=%d",
		side, gameNumber, game.opening, move.Moves, move.WhiteMS, move.BlackMS)
	if err := eng.WriteHangTrace(path); err != nil {
		log.Printf("engine hang trace %s: %v", path, err)
	} else {
		log.Printf("engine hang trace: %s", path)
	}
}
