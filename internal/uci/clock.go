package uci

import (
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// MoveClock records a completed real-clock search. Ply is one-based and
// includes any opening moves. InfoTimeMS is -1 if the search reported no time.
type MoveClock struct {
	Ply                          int
	White                        bool
	GoCommand                    string
	GoAt, BestMoveAt             time.Time
	InfoTimeMS                   int64
	ChargedMS, BankAfterChargeMS int
	TimeForfeit                  bool
	MovesToGo, RenewalMS         int
}

func parseInfoTime(line string) (int64, bool) {
	fields := strings.Fields(line)
	for i, token := range fields[1:] {
		switch token {
		case "string", "pv", "refutation", "currline":
			// These fields consume the rest of the line.
			return 0, false
		case "time":
			if i+2 < len(fields) {
				ms, err := strconv.ParseInt(fields[i+2], 10, 64)
				return ms, err == nil && ms >= 0
			}
			return 0, false
		}
	}
	return 0, false
}

// TimeControl describes either a Fischer clock or a repeating bank. Repeating
// controls carry unused time forward, with no increment and no final period.
type TimeControl struct {
	TimeMs, IncMs, Moves int
}

var controlText = regexp.MustCompile(`^(?:[0-9]+/)?[0-9]+(?:\.[0-9]+)?(?:\+[0-9]+(?:\.[0-9]+)?)?$`)

// ParseTimeControl validates before any subprocess starts. Limits protect the
// 400-ply bank arithmetic on signed 32-bit hosts as well as duration arithmetic.
func ParseTimeControl(text string, maxPlies int) (TimeControl, error) {
	var tc TimeControl
	bad := fmt.Errorf("bad time control %q: want SECONDS[+INC] or MOVES/SECONDS", text)
	if !controlText.MatchString(text) || maxPlies < 1 || maxPlies > 400 {
		return tc, bad
	}
	if before, after, ok := strings.Cut(text, "/"); ok {
		moves, err := strconv.Atoi(before)
		if err != nil || moves < 1 || moves > 1000 || strings.Contains(after, "+") {
			return tc, bad
		}
		tc.Moves, text = moves, after
	}
	parts := strings.Split(text, "+")
	for i, part := range parts {
		_, fraction, _ := strings.Cut(part, ".")
		if len(fraction) > 12 {
			return TimeControl{}, bad
		}
		exact, ok := new(big.Rat).SetString(part)
		minimum, maximum := big.NewRat(1, 1000), big.NewRat(86400, 1)
		if i == 1 {
			minimum, maximum = big.NewRat(0, 1), big.NewRat(3600, 1)
		}
		if !ok || exact.Cmp(minimum) < 0 || exact.Cmp(maximum) > 0 {
			return TimeControl{}, bad
		}
		seconds, _ := strconv.ParseFloat(part, 64)
		if i == 0 {
			tc.TimeMs = int(seconds * 1000)
		} else {
			tc.IncMs = int(seconds * 1000)
		}
	}
	periods := int64(1)
	if tc.Moves > 0 {
		// A FEN can begin on the last move of a period, so the first
		// renewal may arrive after just one searched move. Round up.
		periods += int64(((maxPlies+1)/2 + tc.Moves - 1) / tc.Moves)
	}
	if periods*int64(tc.TimeMs)+int64(tc.IncMs)*int64((maxPlies+1)/2) > 2147483647 {
		return TimeControl{}, bad
	}
	return tc, nil
}

// ClockTrace is emitted for every clocked search, including flags and failures.
// All banks and elapsed times are milliseconds; RemainingMs precedes renewal.
type ClockTrace struct {
	Side        string `json:"side"`
	Move        int    `json:"move"`
	MovesToGo   int    `json:"movestogo"`
	AllottedMs  int    `json:"allotted_ms"`
	WhiteMs     int    `json:"white_ms"`
	BlackMs     int    `json:"black_ms"`
	ElapsedMs   int    `json:"elapsed_ms"`
	RemainingMs int    `json:"remaining_ms"`
	RenewalMs   int    `json:"renewal_ms"`
	AfterMs     int    `json:"after_ms"`
	Flag        bool   `json:"flag"`
	Error       string `json:"error,omitempty"`
}

func movesToGo(period, completed int) int {
	if period == 0 {
		return 0
	}
	return period - completed%period
}

// clockAfterCharge is shared by repeating and Fischer clocks. At the grace
// threshold a move is still in time.
func clockAfterCharge(bank, charged int) (remaining int, flagged bool) {
	remaining = bank - charged
	return remaining, remaining < -int(tcFlagGrace.Milliseconds())
}

func clockSearchCommand(white, black, increment, toGo int) string {
	command := fmt.Sprintf("go wtime %d btime %d winc %d binc %d", white, black, increment, increment)
	if toGo > 0 {
		command += fmt.Sprintf(" movestogo %d", toGo)
	}
	return command
}
