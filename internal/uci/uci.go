// Package uci drives UCI chess-engine subprocesses for self-play and gauntlet
// measurement. It is the hardened harness extracted from cmd/sprt: a retried
// handshake, a warmup move probe, and a UCI "stop" sent when an opponent
// overshoots its movetime budget. Without these, a slow or glitchy external
// engine (Blunder searched 6.6s for an 800ms request) gets forfeited as
// "no-move" and produces a bogus +800 result — keep this the ONE copy.
package uci

import (
	"bufio"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/ehrlich-b/ngn/engine"
	"github.com/ehrlich-b/ngn/internal/claim"
)

// StartFEN is the standard chess starting position.
const StartFEN = "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1"

// Outcome is a game result from the NEW engine's point of view.
type Outcome int

const (
	Loss Outcome = iota
	Draw
	Win
)

// GameResult is one game's outcome plus a short reason (checkmate, draw-rule,
// no-move, ...) for reporting and integrity checks.
type GameResult struct {
	Res    Outcome
	Reason string
}

// GameConfig is the per-game search budget. Real-clock (TCTimeMs), then Nodes,
// then Movetime, then depth is used (in that order). NewDepth/BaseDepth let the
// sides search to different depths (a positive control). MaxMoves caps plies
// before an adjudicated draw. TCTimeMs/TCIncMs select a real tournament clock
// (the I4 instrument): each side gets TCTimeMs to start +TCIncMs per move, the
// harness sends `go wtime/btime/winc/binc` and a side that burns its bank loses
// on time ("time-forfeit") — the ONLY mode that exercises NGN's Tournament time
// management and can see flag-outs.
type GameConfig struct {
	NewDepth, BaseDepth, Movetime, Nodes, MaxMoves int
	TCTimeMs, TCIncMs                              int
	TCMoves                                        int              // MOVES/SECONDS, zero selects Fischer increment
	Trace                                          func(ClockTrace) // optional per-search clock audit
	// MovesOut, if non-nil, receives the full UCI move list from the start
	// position (opening + played moves) when the game ends, so a caller can
	// reconstruct/replay the game (e.g. the M1 loss-classification PGN capture).
	// Opt-in: nil for callers that only need the result.
	MovesOut *[]string
	// ClockOut receives clock samples for searches that return a bestmove in
	// real-clock games. Opening moves consume no time and produce no samples.
	ClockOut *[]MoveClock
	// ClockNow supplies measurement timestamps for replay. A nil clock uses
	// wall time. Search deadlines always use the live clock.
	ClockNow func() time.Time
	// Adj configures early game adjudication. The zero value is fully disabled, so
	// callers that leave it unset play games out exactly as before.
	Adj AdjConfig
	// OnMoveTimeout enables a hard stdout deadline and runs before the
	// existing engine-error outcome. The callback may read Moves until it returns.
	OnMoveTimeout func(*Engine, MoveTimeout)
}

// MoveTimeout describes the game when the search timed out. In real-clock
// games the mover's clock includes the elapsed search time and can be negative.
type MoveTimeout struct {
	NewToMove        bool
	Moves            []string
	WhiteMS, BlackMS int
}

// AdjConfig configures early game adjudication (cutechess/fastchess-style), the
// mill-throughput lever: a decided game is called before the 200-ply cap instead
// of playing dead moves, and a clearly-won game that would otherwise reach the cap
// as a "max-moves" draw is scored correctly. The ZERO VALUE is fully disabled
// (both thresholds 0) so a game plays out exactly as before; a run opts in via
// cmd/sprt flags. Both rules are TWO-SIDED by construction: a streak of >=2
// consecutive searched plies necessarily spans both engines' evals, so a single
// side's mis-eval cannot adjudicate alone. All scores are centipawns in White's
// POV. Requires an A/A validation (base-vs-base still centers on 0 with
// adjudication ON) before it is trusted for a verdict.
type AdjConfig struct {
	ResignScore  int // decisive if |white-POV score| >= this for ResignPlies plies (consistent winner); 0 disables
	ResignPlies  int // consecutive searched plies required (>=2 => two-sided)
	DrawScore    int // draw if |white-POV score| <= this for DrawPlies plies past DrawMinPlies; 0 disables
	DrawPlies    int
	DrawMinPlies int // no draw adjudication before this many total plies have been played
}

// Engine is a persistent UCI subprocess.
type Engine struct {
	cmd    *exec.Cmd
	stdin  *bufio.Writer
	stdout *bufio.Scanner
	output *os.File
	diag   *engineDiagnostics
	// Moves/Overshoots track movetime-mode compliance for the gauntlet's integrity
	// guard; Overshoots counts moves that arrived well after the `stop` deadline
	// (the engine ignored `stop`). Reset per anchor via ResetCounters. Touched only
	// by the single goroutine running the game, so no synchronization is needed.
	Moves      int
	Overshoots int
	// LastScoreCp is the most recent `score cp`/`score mate` value from the engine's
	// last GetMove, in the MOVING side's POV (mate mapped to ±mateAdjScore).
	// LastScoreValid is false when that search emitted no score line. Same
	// single-goroutine ownership as Moves/Overshoots — no synchronization.
	LastScoreCp    int
	LastScoreValid bool
	// SearchError persists an engine-reported fault for the process lifetime.
	SearchError string
}

// overshootGrace is how long past the stop deadline a move may arrive before we
// count it as an overshoot. Generous enough to absorb OS/scheduling jitter on
// throttled E-cores, tight enough to flag a multi-second `stop`-ignore.
const overshootGrace = 2 * time.Second

// stopGrace is how long past the movetime budget we wait before forcing `stop`.
// Small on purpose: an engine that ignores `go movetime` and only stops here should
// burn ~the same wall clock as one that self-limits to the budget, so neither side
// gets a time-odds edge (a movetime-honoring engine returns before this fires).
const stopGrace = 200 * time.Millisecond

// tcFlagGrace is how far past its remaining bank a move may arrive in real-clock
// mode before it counts as flagging. Absorbs measurement/IPC/scheduling jitter on
// throttled E-cores (a well-behaved engine reserves its own move-overhead and
// returns BEFORE the bank empties); a real flag overshoots by far more than this.
const tcFlagGrace = 300 * time.Millisecond

// Start launches the engine at path, completes the UCI handshake, and verifies it
// actually EMITS a move (warmup probe), retrying up to 3× on failure. Returns nil
// if it never comes up — callers MUST treat nil as fatal rather than play games
// (a dead engine forfeits every game as "no-move" → bogus +800).
func Start(path, name string, lowPower bool) *Engine {
	return StartWithOptions(path, name, lowPower, nil)
}

// StartWithOptions applies ordered setoption commands before readiness and warmup.
// Commands are constructed by the caller; options persist across ucinewgame.
func StartWithOptions(path, name string, lowPower bool, options []string) *Engine {
	return startWithAttempts(path, name, lowPower, options, 3)
}

// StartWithOptionsOnce performs one handshake and warmup, without retrying.
func StartWithOptionsOnce(path, name string, lowPower bool, options []string) *Engine {
	return startWithAttempts(path, name, lowPower, options, 1)
}

func startWithAttempts(path, name string, lowPower bool, options []string, attempts int) *Engine {
	for attempt := 1; attempt <= attempts; attempt++ {
		var cmd *exec.Cmd
		if lowPower && runtime.GOOS == "darwin" {
			cmd = exec.Command("taskpolicy", "-b", path)
		} else {
			cmd = exec.Command(path)
		}
		e, err := startProcess(cmd)
		if err != nil {
			log.Printf("failed to start %s (%s): %v", name, path, err)
			return nil
		}
		Send(e, "uci")
		if !WaitFor(e, "uciok", 15*time.Second) {
			log.Printf("%s (%s): no uciok within 15s (attempt %d/%d)", name, path, attempt, attempts)
			Stop(e)
			continue
		}
		for _, option := range options {
			Send(e, option)
		}
		Send(e, "isready")
		if !WaitFor(e, "readyok", 15*time.Second) {
			log.Printf("%s (%s): no readyok within 15s (attempt %d/%d)", name, path, attempt, attempts)
			Stop(e)
			continue
		}
		// Warmup probe: confirm the engine EMITS a move, not just that it handshakes.
		// The observed failure was a process answering uci/isready but producing no
		// bestmove, forfeiting every game as "no-move".
		Send(e, "position startpos")
		if mv, err := getMoveChecked(e, "go movetime 200", 10*time.Second, 1500*time.Millisecond, nil, nil, false, false); err != nil || mv == "" {
			log.Printf("%s (%s): warmup search failed: %v (attempt %d/%d)", name, path, err, attempt, attempts)
			if e.SearchError != "" {
				Stop(e)
				return nil
			}
			Stop(e)
			continue
		}
		return e
	}
	return nil
}

// Reset issues ucinewgame between games and confirms readiness. A rejected
// configuration must never proceed to a scored game, even if readyok follows.
func Reset(e *Engine) bool {
	Send(e, "ucinewgame")
	Send(e, "isready")
	return WaitFor(e, "readyok", 5*time.Second)
}

// Send writes a single UCI command line to the engine.
func Send(e *Engine, cmd string) {
	e.stdin.WriteString(cmd + "\n")
	e.stdin.Flush()
}

// WaitFor scans stdout until a line contains expected or the timeout elapses.
func WaitFor(e *Engine, expected string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if e.stdout.Scan() {
			if expected == "readyok" && strings.HasPrefix(e.stdout.Text(), "info string error") {
				log.Printf("engine rejected configuration: %s", e.stdout.Text())
				return false
			}
			if strings.Contains(e.stdout.Text(), expected) {
				return true
			}
		} else {
			return false
		}
	}
	return false
}

// GetMove sends goCmd and returns the bestmove. If stopAfter > 0 and no bestmove
// has arrived by then, it sends UCI "stop" to force one — covering opponents that
// ignore/overshoot their movetime budget — then waits up to timeout for the reply.
func GetMove(e *Engine, goCmd string, timeout, stopAfter time.Duration) string {
	move, _ := getMoveChecked(e, goCmd, timeout, stopAfter, nil, nil, false, false)
	return move
}

// GetMoveChecked preserves engine-reported search failures, even if the engine
// recovers and emits a legal bestmove. Such a search cannot certify a clean game.
func GetMoveChecked(e *Engine, goCmd string, timeout, stopAfter time.Duration) (string, error) {
	return getMoveChecked(e, goCmd, timeout, stopAfter, nil, nil, false, true)
}

var errMoveTimeout = errors.New("engine search ended without bestmove")

func getMoveChecked(e *Engine, goCmd string, timeout, stopAfter time.Duration, clock *MoveClock, now func() time.Time, reportTimeout, enforceDeadline bool) (string, error) {
	e.LastScoreValid = false
	if e.SearchError != "" {
		return "", fmt.Errorf("engine search failed: %s", e.SearchError)
	}
	if clock != nil {
		clock.GoCommand = goCmd
		clock.InfoTimeMS = -1
		clock.GoAt = now()
	}
	Send(e, goCmd)
	start := time.Now()
	deadline := start.Add(timeout)
	// Keep the SPRT read deadline when the caller can collect a stack dump
	// and retire the timed-out process. Other bounded searches kill it here.
	readDeadline := false
	if reportTimeout && e.output != nil {
		if err := e.output.SetReadDeadline(deadline); err != nil {
			log.Printf("cannot set engine stdout deadline: %v", err)
		} else {
			readDeadline = true
			defer e.output.SetReadDeadline(time.Time{})
		}
	}
	stopAt := start.Add(stopAfter)
	stopSent := false
	if enforceDeadline {
		// Scan blocks while an engine is silent. Join the stop callback before
		// returning so it cannot write into the next search.
		if stopAfter > 0 {
			defer searchDeadline(stopAfter, func() { Send(e, "stop") })()
		}
		if !readDeadline && e.cmd != nil && e.cmd.Process != nil {
			defer searchDeadline(timeout, func() { _ = e.cmd.Process.Kill() })()
		}
	}
	for time.Now().Before(deadline) {
		if !enforceDeadline && stopAfter > 0 && !stopSent && time.Now().After(stopAt) {
			Send(e, "stop")
			stopSent = true
		}
		if e.stdout.Scan() {
			line := e.stdout.Text()
			if strings.HasPrefix(line, "info string error") {
				e.SearchError = line
				e.LastScoreValid = false
				return "", fmt.Errorf("engine search failed: %s", line)
			}
			if strings.HasPrefix(line, "info ") {
				if sc, ok := parseScore(line); ok {
					e.LastScoreCp = sc
					e.LastScoreValid = true
				}
				if clock != nil {
					if ms, ok := parseInfoTime(line); ok {
						clock.InfoTimeMS = ms
					}
				}
			}
			if strings.HasPrefix(line, "bestmove ") {
				if clock != nil {
					clock.BestMoveAt = now()
				}
				parts := strings.Fields(line)
				if len(parts) >= 2 {
					// Movetime-compliance bookkeeping: a move that arrives well past
					// the stop deadline means the engine ignored `stop` (older Blunder),
					// so the gauntlet can skip it instead of measuring a distorted TC.
					if stopAfter > 0 {
						e.Moves++
						if time.Since(start) > stopAfter+overshootGrace {
							e.Overshoots++
						}
					}
					return parts[1], nil
				}
			}
		} else {
			if errors.Is(e.stdout.Err(), os.ErrDeadlineExceeded) || (enforceDeadline && !time.Now().Before(deadline)) {
				return "", errMoveTimeout
			}
			return "", fmt.Errorf("engine search stdout closed: %v", e.stdout.Err())
		}
	}
	return "", errMoveTimeout
}

// searchDeadline returns a cancellation function that also joins a callback
// already in flight. The caller owns stdin again after cancellation completes.
func searchDeadline(after time.Duration, callback func()) func() {
	done := make(chan struct{})
	timer := time.AfterFunc(after, func() {
		defer close(done)
		callback()
	})
	return func() {
		if !timer.Stop() {
			<-done
		}
	}
}

// Analyze sends goCmd and returns every stdout line up to and including the
// bestmove line (or until timeout). Unlike GetMove it keeps the `info` lines,
// so callers can parse MultiPV scores — used for Stockfish oracle labelling.
func Analyze(e *Engine, goCmd string, timeout time.Duration) []string {
	Send(e, goCmd)
	deadline := time.Now().Add(timeout)
	var lines []string
	for time.Now().Before(deadline) {
		if e.stdout.Scan() {
			line := e.stdout.Text()
			lines = append(lines, line)
			if strings.HasPrefix(line, "bestmove ") {
				return lines
			}
		}
	}
	return lines
}

// ResetCounters zeroes the movetime-compliance counters; call it per anchor after
// the warmup/probe moves so only the rated games feed the integrity guard.
func ResetCounters(e *Engine) {
	e.Moves = 0
	e.Overshoots = 0
}

// RespectsMovetime probes whether the engine returns a move near the requested
// movetime, sending `stop` exactly as a real game does. Engines that ignore both
// `go movetime` and `stop` (older Blunder) blow past the budget and the stop
// grace; the gauntlet skips them rather than silently measure at a distorted,
// over-clocked time control. Returns whether it complied and the observed time.
func RespectsMovetime(e *Engine, movetimeMs int) (bool, time.Duration) {
	budget := time.Duration(movetimeMs) * time.Millisecond
	stopAfter := budget + stopGrace
	Send(e, "position startpos")
	start := time.Now()
	mv := GetMove(e, fmt.Sprintf("go movetime %d", movetimeMs), budget+30*time.Second, stopAfter)
	took := time.Since(start)
	return mv != "" && took <= stopAfter+overshootGrace, took
}

// Stop quits the engine and kills the process.
func Stop(e *Engine) {
	if e == nil { // a failed (re)start returns nil; tolerate stopping it
		return
	}
	Send(e, "quit")
	select {
	case <-e.diag.exited:
	case <-time.After(50 * time.Millisecond):
	}
	Kill(e)
}

// PowerNote describes the core-affinity routing, for display.
func PowerNote(lowPower bool) string {
	if lowPower && runtime.GOOS == "darwin" {
		return " | E-cores (taskpolicy -b)"
	}
	return ""
}

// SideToMoveIsNew reports whether the NEW engine is to move.
func SideToMoveIsNew(pos *engine.Position, newIsWhite bool) bool {
	return (pos.Turn() == engine.White) == newIsWhite
}

// terminalResult checks authoritative chess terminal states before a cap or
// score-based adjudication can classify the same position as a draw.
func terminalResult(pos *engine.Position, newIsWhite bool) (GameResult, bool) {
	if legal := engine.GenerateLegalMoves(pos); len(legal) == 0 {
		if pos.IsInCheck() {
			// Side to move is checkmated; the side that just moved won.
			if !SideToMoveIsNew(pos, newIsWhite) {
				return GameResult{Win, "checkmate"}, true
			}
			return GameResult{Loss, "checkmate"}, true
		}
		return GameResult{Draw, "stalemate"}, true
	}
	if pos.IsFIDEDrawRule() {
		return GameResult{Draw, "draw-rule"}, true
	}
	if claim.Insufficient(pos) {
		return GameResult{Draw, "insufficient-material"}, true
	}
	return GameResult{}, false
}

// mateAdjScore is the ± centipawn sentinel a `score mate` is mapped to, larger
// than any resign threshold so a forced mate always reads as decisive.
const mateAdjScore = 100000

func absCp(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// parseScore extracts a UCI `score cp N` / `score mate N` value from an info line,
// in the MOVING side's POV (mate mapped to ±mateAdjScore). ok is false when the
// line carries no score token (info string / currmove lines).
func parseScore(line string) (int, bool) {
	f := strings.Fields(line)
	for i := 0; i+2 < len(f); i++ {
		if f[i] != "score" {
			continue
		}
		switch f[i+1] {
		case "cp":
			if v, err := strconv.Atoi(f[i+2]); err == nil {
				return v, true
			}
		case "mate":
			if v, err := strconv.Atoi(f[i+2]); err == nil {
				if v >= 0 {
					return mateAdjScore, true
				}
				return -mateAdjScore, true
			}
		}
		return 0, false
	}
	return 0, false
}

// adjState carries a single game's adjudication streaks.
type adjState struct {
	winStreak, winSign int
	drawStreak         int
}

// record folds one searched ply's white-POV score in (ply = total plies played so
// far incl. opening) and reports whether a verdict fired. On a win it also reports
// whether WHITE is the winner. A streak of >=2 plies spans both engines, so the
// verdict is two-sided.
func (a *adjState) record(cfg AdjConfig, whitePov, ply int) (fired, whiteWins, isDraw bool) {
	if cfg.ResignScore > 0 && absCp(whitePov) >= cfg.ResignScore {
		sign := 1
		if whitePov < 0 {
			sign = -1
		}
		if a.winStreak > 0 && a.winSign == sign {
			a.winStreak++
		} else {
			a.winStreak, a.winSign = 1, sign
		}
		if a.winStreak >= cfg.ResignPlies {
			return true, sign > 0, false
		}
	} else {
		a.winStreak, a.winSign = 0, 0
	}
	if cfg.DrawScore > 0 && absCp(whitePov) <= cfg.DrawScore {
		a.drawStreak++
		if ply >= cfg.DrawMinPlies && a.drawStreak >= cfg.DrawPlies {
			return true, false, true
		}
	} else {
		a.drawStreak = 0
	}
	return false, false, false
}

// PlayGame plays one game from the start position through the opening line,
// alternating the two engines by color, and returns the result from NEW's point
// of view. Game ends are detected authoritatively via the engine package.
func PlayGame(newEng, baseEng *Engine, opening []string, newIsWhite bool, cfg GameConfig) GameResult {
	if !Reset(newEng) {
		log.Printf("engine-error: new engine failed readiness before game")
		return GameResult{Loss, "engine-error"}
	}
	if !Reset(baseEng) {
		log.Printf("engine-error: base engine failed readiness before game")
		return GameResult{Win, "engine-error"}
	}

	// An opening is either a list of UCI moves from the standard start, or a single
	// element that is a full FEN (detected by '/') seeding the game from a specific
	// position — e.g. a balanced endgame book that concentrates the signal for an
	// endgame eval change instead of diluting it across a full game from move 1.
	startPos := StartFEN
	openingMoves := opening
	if len(opening) == 1 && strings.Contains(opening[0], "/") {
		startPos = opening[0]
		openingMoves = nil
	}

	pos, err := engine.ParseFEN(startPos)
	if err != nil {
		return GameResult{Draw, "fen-error"}
	}
	// ParseFEN already records the initial position once. Incrementing it
	// again adjudicates the first return to the root as a threefold draw.

	moves := make([]string, 0, cfg.MaxMoves)
	if cfg.MovesOut != nil {
		defer func() { *cfg.MovesOut = moves }()
	}
	for _, mv := range openingMoves {
		m, err := engine.ParseUCIMove(pos, mv)
		if err != nil {
			return GameResult{Draw, "bad-opening"}
		}
		if _, _, _, ok := pos.GameMakeMove(m); !ok {
			return GameResult{Draw, "illegal-opening"}
		}
		moves = append(moves, mv)
	}

	// Real-clock bank per side (ms), used only when cfg.TCTimeMs > 0. Openings are
	// free (played above before the clock starts), as in normal play.
	whiteMs, blackMs := cfg.TCTimeMs, cfg.TCTimeMs
	// Book moves are free but count toward the period. A FEN starts with one
	// fresh bank and the phase given by its fullmove number and active color.
	whiteMoves, blackMoves := 0, 0
	if cfg.TCMoves > 0 || cfg.Trace != nil {
		fields := strings.Fields(startPos)
		fullmove, _ := strconv.Atoi(fields[5])
		if cfg.TCMoves > 0 && (fullmove < 1 || cfg.TCMoves > 1000 || fullmove > int(^uint(0)>>1)-cfg.MaxMoves) {
			return GameResult{Draw, "clock-error"}
		}
		whiteMoves, blackMoves = fullmove-1, fullmove-1
		if fields[1] == "b" {
			whiteMoves++
		}
		for i := range openingMoves {
			if (i%2 == 0) == (fields[1] == "w") {
				whiteMoves++
			} else {
				blackMoves++
			}
		}
	}

	// Position prefix sent to the engines each move: "startpos" for a normal game,
	// or "fen <FEN>" when the game was seeded from a book FEN.
	posPrefix := "startpos"
	if startPos != StartFEN {
		posPrefix = "fen " + startPos
	}

	now, since := time.Now, time.Since
	if cfg.ClockNow != nil {
		now = cfg.ClockNow
		since = func(start time.Time) time.Duration { return now().Sub(start) }
	}
	var adj adjState
	for {
		if result, terminal := terminalResult(pos, newIsWhite); terminal {
			return result
		}
		if len(moves) >= cfg.MaxMoves {
			return GameResult{Draw, "max-moves"}
		}

		newToMove := SideToMoveIsNew(pos, newIsWhite)
		moverWhite := pos.Turn() == engine.White
		eng, d := baseEng, cfg.BaseDepth
		if newToMove {
			eng, d = newEng, cfg.NewDepth
		}
		posCmd := "position " + posPrefix
		if len(moves) > 0 {
			posCmd += " moves " + strings.Join(moves, " ")
		}
		Send(eng, posCmd)
		completed, rem := &blackMoves, &blackMs
		if moverWhite {
			completed, rem = &whiteMoves, &whiteMs
		}
		toGo := movesToGo(cfg.TCMoves, *completed)
		var trace ClockTrace
		if cfg.Trace != nil {
			trace = ClockTrace{Side: "black", Move: *completed + 1, MovesToGo: toGo, AllottedMs: cfg.TCTimeMs, WhiteMs: whiteMs, BlackMs: blackMs}
			if moverWhite {
				trace.Side = "white"
			}
		}
		var goCmd string
		var timeout, stopAfter time.Duration
		if cfg.TCTimeMs > 0 {
			// Real tournament clock: hand the engine both banks + increment and let
			// its own time management decide. stopAfter forces a hung/over-spending
			// engine to yield just past its remaining bank so we can record the flag.
			myMs := *rem
			goCmd = clockSearchCommand(whiteMs, blackMs, cfg.TCIncMs, toGo)
			stopAfter = time.Duration(myMs)*time.Millisecond + tcFlagGrace
			timeout = time.Duration(myMs)*time.Millisecond + 30*time.Second
		} else if cfg.Nodes > 0 {
			goCmd = fmt.Sprintf("go nodes %d", cfg.Nodes)
			timeout = 60 * time.Second
		} else if cfg.Movetime > 0 {
			goCmd = fmt.Sprintf("go movetime %d", cfg.Movetime)
			// Force-stop at budget + a small grace so an engine ignoring movetime
			// still searches ~the same wall time as a movetime-honoring one (equal
			// TC); allow +30s hard for it to actually answer the "stop".
			stopAfter = time.Duration(cfg.Movetime)*time.Millisecond + stopGrace
			timeout = time.Duration(cfg.Movetime)*time.Millisecond + 30*time.Second
		} else {
			goCmd = fmt.Sprintf("go depth %d", d)
			timeout = 180 * time.Second
		}
		var sample MoveClock
		var clock *MoveClock
		if cfg.ClockOut != nil && cfg.TCTimeMs > 0 {
			clock = &sample
		}
		moveStart := now()
		mv, searchErr := getMoveChecked(eng, goCmd, timeout, stopAfter, clock, now, cfg.OnMoveTimeout != nil, cfg.TCMoves > 0)
		if searchErr != nil {
			elapsedMS := int(since(moveStart).Milliseconds())
			if cfg.Trace != nil && cfg.TCTimeMs > 0 {
				trace.ElapsedMs = elapsedMS
				trace.RemainingMs = *rem - elapsedMS
				trace.AfterMs, trace.Error = trace.RemainingMs, searchErr.Error()
				cfg.Trace(trace)
			}
			log.Printf("engine-error: %v", searchErr)
			if searchErr == errMoveTimeout && cfg.OnMoveTimeout != nil {
				if cfg.TCTimeMs > 0 {
					*rem -= elapsedMS
				}
				cfg.OnMoveTimeout(eng, MoveTimeout{NewToMove: newToMove, Moves: moves, WhiteMS: whiteMs, BlackMS: blackMs})
			}
			reason := "engine-error"
			if eng.SearchError != "" {
				reason = "search-error"
			}
			if newToMove {
				return GameResult{Loss, reason}
			}
			return GameResult{Win, reason}
		}
		if cfg.TCTimeMs > 0 {
			// Deduct wall time from the mover's bank; an overshoot past the grace is a
			// flag (loss on time) and ends the game before the move is even applied.
			charged := int(since(moveStart).Milliseconds())
			remaining, flagged := clockAfterCharge(*rem, charged)
			*rem = remaining
			trace.ElapsedMs = charged
			trace.RemainingMs, trace.AfterMs, trace.Flag = *rem, *rem, flagged
			if clock != nil {
				clock.Ply = len(moves) + 1
				clock.White = moverWhite
				clock.ChargedMS = charged
				clock.BankAfterChargeMS = *rem
				clock.TimeForfeit = flagged
				clock.MovesToGo = toGo
				*cfg.ClockOut = append(*cfg.ClockOut, sample)
			}
			if flagged {
				if cfg.Trace != nil {
					cfg.Trace(trace)
				}
				if newToMove {
					return GameResult{Loss, "time-forfeit"}
				}
				return GameResult{Win, "time-forfeit"}
			}
			*rem += cfg.TCIncMs // Fischer increment for the completed move
			trace.AfterMs = *rem
		}
		if mv == "" || mv == "(none)" {
			// Engine failed to produce a move though legal moves exist: count it
			// as a loss for the offending side so a flaky binary can't masquerade.
			if newToMove {
				return GameResult{Loss, "no-move"}
			}
			return GameResult{Win, "no-move"}
		}
		m, err := engine.ParseUCIMove(pos, mv)
		if err != nil {
			if newToMove {
				return GameResult{Loss, "illegal-move"}
			}
			return GameResult{Win, "illegal-move"}
		}
		if _, _, _, ok := pos.GameMakeMove(m); !ok {
			if newToMove {
				return GameResult{Loss, "illegal-move"}
			}
			return GameResult{Win, "illegal-move"}
		}
		if cfg.TCTimeMs > 0 {
			(*completed)++
			if cfg.TCMoves > 0 && *completed%cfg.TCMoves == 0 {
				*rem += cfg.TCTimeMs
				trace.RenewalMs = cfg.TCTimeMs
				if clock != nil {
					(*cfg.ClockOut)[len(*cfg.ClockOut)-1].RenewalMS = cfg.TCTimeMs
				}
			}
			trace.AfterMs = *rem
			if cfg.Trace != nil {
				cfg.Trace(trace)
			}
		}
		moves = append(moves, mv)

		// A move can deliver mate, stalemate, or a FIDE draw exactly on the cap.
		// These authoritative outcomes also outrank score-based adjudication.
		if result, terminal := terminalResult(pos, newIsWhite); terminal {
			return result
		}

		// Early adjudication (opt-in via cfg.Adj; opening plies feed no score so the
		// streaks only accrue over searched moves). Convert the mover's score to
		// White's POV, then let the two-sided streaks decide.
		if eng.LastScoreValid {
			whitePov := eng.LastScoreCp
			if !moverWhite {
				whitePov = -whitePov
			}
			if fired, whiteWins, isDraw := adj.record(cfg.Adj, whitePov, len(moves)); fired {
				if isDraw {
					return GameResult{Draw, "adj-draw"}
				}
				if whiteWins == newIsWhite {
					return GameResult{Win, "adj-win"}
				}
				return GameResult{Loss, "adj-win"}
			}
		} else {
			adj = adjState{} // no score this ply: conservatively reset the streaks
		}
	}
}

// builtinOpenings are standard, roughly-balanced lines to ~ply 5 as UCI move
// sequences from the start position; each is played twice (colors reversed).
var builtinOpenings = []string{
	"e2e4 e7e5 g1f3 b8c6 f1b5", // Ruy Lopez
	"e2e4 e7e5 g1f3 b8c6 f1c4", // Italian
	"e2e4 e7e5 g1f3 b8c6 d2d4", // Scotch
	"e2e4 e7e5 g1f3 g8f6",      // Petrov
	"e2e4 e7e5 f1c4",           // Bishop's Opening
	"e2e4 c7c5 g1f3 d7d6",      // Sicilian Najdorf-ish
	"e2e4 c7c5 g1f3 b8c6",      // Sicilian
	"e2e4 c7c5 b1c3",           // Closed Sicilian
	"e2e4 c7c5 c2c3",           // Alapin
	"e2e4 e7e6 d2d4 d7d5",      // French
	"e2e4 c7c6 d2d4 d7d5",      // Caro-Kann
	"e2e4 d7d6 d2d4 g8f6",      // Pirc
	"e2e4 g7g6 d2d4 f8g7",      // Modern
	"d2d4 d7d5 c2c4 e7e6",      // QGD
	"d2d4 d7d5 c2c4 c7c6",      // Slav
	"d2d4 d7d5 g1f3 g8f6",      // symmetric d4
	"d2d4 g8f6 c2c4 e7e6",      // Nimzo/QID
	"d2d4 g8f6 c2c4 g7g6",      // KID/Grunfeld
	"d2d4 f7f5",                // Dutch
	"d2d4 e7e6",                // various
	"c2c4 e7e5",                // English reversed Sicilian
	"c2c4 c7c5",                // Symmetric English
	"g1f3 d7d5 g2g3",           // Reti/KIA
	"g1f3 g8f6 c2c4",           // English/Indian
}

// LoadOpenings reads opening move-sequences (one per line) from path, or returns
// the built-in set when path is empty. Illegal lines are skipped with a warning.
func LoadOpenings(path string) ([][]string, error) {
	lines := builtinOpenings
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		lines = strings.Split(string(data), "\n")
	}
	var out [][]string
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		if strings.Contains(ln, "/") {
			// A full FEN start position (one per line), not a move list. Stored as a
			// single-element slice so PlayGame seeds from it directly.
			if _, err := engine.ParseFEN(ln); err == nil {
				out = append(out, []string{ln})
			} else {
				fmt.Printf("WARNING: skipping invalid FEN opening line: %s\n", ln)
			}
			continue
		}
		mvs := strings.Fields(ln)
		if validOpening(mvs) {
			out = append(out, mvs)
		} else {
			fmt.Printf("WARNING: skipping illegal opening line: %s\n", ln)
		}
	}
	return out, nil
}

func validOpening(mvs []string) bool {
	pos, err := engine.ParseFEN(StartFEN)
	if err != nil {
		return false
	}
	for _, mv := range mvs {
		m, err := engine.ParseUCIMove(pos, mv)
		if err != nil {
			return false
		}
		if _, _, _, ok := pos.GameMakeMove(m); !ok {
			return false
		}
	}
	return len(mvs) > 0
}
