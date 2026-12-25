package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type clockRecord struct {
	GameID            string   `json:"game_id"`
	Ply               int      `json:"ply"`
	Side              string   `json:"side"`
	Engine            string   `json:"engine"`
	GoCommand         string   `json:"go"`
	GoNS              int64    `json:"go_ns"`
	BestMoveNS        int64    `json:"bestmove_ns"`
	InfoTimeMS        *int64   `json:"info_time_ms"`
	ChargedMS         int      `json:"charged_ms"`
	BankAfterChargeMS int      `json:"bank_after_charge_ms"`
	RunnerLatencyMS   *float64 `json:"runner_latency_ms"`
	TimeForfeit       bool     `json:"time_forfeit"`
	MovesToGo         int      `json:"movestogo,omitempty"`
	RenewalMS         int      `json:"renewal_ms,omitempty"`
}

// The result collector serializes samples after each game, outside its clock.
type clockLog struct {
	file   *os.File
	buffer *bufio.Writer
	json   *json.Encoder
}

func openClockLog(pgnPath string) (*clockLog, error) {
	path := strings.TrimSuffix(pgnPath, filepath.Ext(pgnPath)) + ".clock.jsonl"
	// O_EXCL also prevents an existing symlink or hard link from redirecting
	// telemetry into the PGN or another file.
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return nil, err
	}
	buffer := bufio.NewWriter(file)
	return &clockLog{file, buffer, json.NewEncoder(buffer)}, nil
}

func (log *clockLog) Close() error {
	return errors.Join(log.buffer.Flush(), log.file.Close())
}

func (log *clockLog) writeGame(epoch time.Time, game gameOutcome, cfg runConfig) error {
	gameID := cfg.clockGamePrefix + "/" + game.round()
	candidate, base := filepath.Base(cfg.newPath), filepath.Base(cfg.basePath)
	for _, move := range game.clock {
		side, engine := "black", base
		if move.White {
			side = "white"
		}
		if move.White == game.game.newIsWhite {
			engine = candidate
		}
		row := clockRecord{
			GameID: gameID, Ply: move.Ply, Side: side, Engine: engine, GoCommand: move.GoCommand,
			GoNS: move.GoAt.Sub(epoch).Nanoseconds(), BestMoveNS: move.BestMoveAt.Sub(epoch).Nanoseconds(),
			ChargedMS: move.ChargedMS, BankAfterChargeMS: move.BankAfterChargeMS, TimeForfeit: move.TimeForfeit,
			MovesToGo: move.MovesToGo, RenewalMS: move.RenewalMS,
		}
		if move.InfoTimeMS >= 0 {
			row.InfoTimeMS = &move.InfoTimeMS
			latency := float64(row.BestMoveNS-row.GoNS)/1e6 - float64(move.InfoTimeMS)
			row.RunnerLatencyMS = &latency
		}
		if err := log.json.Encode(row); err != nil {
			return err
		}
	}
	return log.buffer.Flush()
}
