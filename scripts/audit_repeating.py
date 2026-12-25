#!/usr/bin/env python3
"""Audit a completed, optionally batched, repeating-clock A/A control."""
import argparse
from collections import Counter, deque
from dataclasses import dataclass
from decimal import Decimal
import gzip
import json
import math
from pathlib import Path
import re

START_FEN = 'rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1'


@dataclass
class Game:
    tags: dict
    fen: tuple
    book_moves: tuple
    searches: deque


@dataclass
class BatchAudit:
    pgn_path: Path
    trace_path: Path
    pgn: str
    terminations: Counter
    searches: int
    renewals: int


def opening_key(game):
    placement, turn, castling, en_passant, _, _ = game.fen
    # FEN counters affect play and clock phase. Alternate encodings of the
    # same board or castling rights still represent the same opening.
    placement = re.sub(r'[1-8]', lambda run: '.' * int(run[0]), placement)
    rights = frozenset(castling)
    return placement, turn, rights, en_passant, game.book_moves


def pgn_searches(pgn, pairs):
    """Read the native writer's tag/movetext blocks and list each searched ply."""
    blocks = re.split(r'\n[ \t]*\n', pgn.strip())
    if len(blocks) % 2:
        raise ValueError('missing PGN movetext or tags')
    games = {}
    for headers, movetext in zip(blocks[::2], blocks[1::2]):
        tags = {}
        for line in headers.splitlines():
            tag = re.fullmatch(r'\[(\w+) "([^"]*)"\]', line)
            if not tag or tag[1] in tags:
                raise ValueError('invalid PGN tags')
            tags[tag[1]] = tag[2]
        match = re.fullmatch(r'([1-9][0-9]*)\.([12])', tags.get('Round', ''))
        if not match:
            raise ValueError('invalid PGN round')
        key = (int(match[1]) - 1, match[2] == '1')
        if key in games or key[0] >= pairs:
            raise ValueError('missing reversed-color opening pairs')

        opening = tags.get('OpeningPlies', '')
        if not re.fullmatch(r'[0-9]+', opening):
            raise ValueError('missing or invalid PGN opening ply count')
        opening = int(opening)
        fen = START_FEN.split()
        if 'FEN' in tags:
            fen = tags['FEN'].split()
            if (len(fen) != 6 or fen[1] not in ('w', 'b') or
                    not re.fullmatch(r'[1-9][0-9]*', fen[5]) or opening):
                raise ValueError('invalid PGN FEN opening')
        side, move = 'white' if fen[1] == 'w' else 'black', int(fen[5])

        tokens = movetext.split()
        if not tokens or tokens.pop() != tags.get('Result'):
            raise ValueError('PGN movetext result mismatch')
        plies = []
        book_moves = []
        tokens = iter(tokens)
        for token in tokens:
            if side == 'white' or not plies:
                marker = f'{move}.' if side == 'white' else f'{move}...'
                if token != marker:
                    raise ValueError('invalid PGN move numbering')
                token = next(tokens, '')
            if not re.fullmatch(r'(?:[KQRBN]?[a-h]?[1-8]?x?[a-h][1-8](?:=[QRBN])?|O-O(?:-O)?)[+#]?', token):
                raise ValueError('invalid PGN move token')
            if len(plies) < opening:
                book_moves.append(token)
            plies.append((side, move))
            if side == 'black':
                move += 1
            side = 'black' if side == 'white' else 'white'
        if opening > len(plies):
            raise ValueError('PGN opening ply count exceeds movetext')
        if opening == len(plies):
            raise ValueError('PGN game has no searched plies')
        games[key] = Game(tags, tuple(fen), tuple(book_moves), deque(plies[opening:]))
    if len(games) != 2 * pairs:
        raise ValueError('missing reversed-color opening pairs')
    return games


def check_crash_log(binary):
    crash_log = Path(binary).with_name('ngn_crashes.log')
    if crash_log.exists() and re.search(r'PANIC RECOVERED|NGN ENGINE PANIC|STACK TRACE:', crash_log.read_text()):
        raise ValueError('engine crash log contains a recovered panic')


def audit_batch(row, seen_openings):
    """Check the native artifacts before counting any of a batch's pairs."""
    directory = Path(row['log']).parent
    pgn_path, trace_path = directory / 'games.pgn', directory / 'clock.jsonl.gz'
    pgn = pgn_path.read_text()
    pgn_games = pgn_searches(pgn, row['pairs'])
    period, seconds = row['time_control'].split('/')
    period, initial_ms = int(period), int(float(seconds) * 1000)
    wdl, bins = [0] * 3, [0] * 5
    points = Counter()
    reasons = Counter()
    banks = {}
    for key, game in pgn_games.items():
        tags = game.tags
        reason = tags.get('Termination')
        if reason not in ('checkmate', 'stalemate', 'draw-rule', 'max-moves'):
            raise ValueError('missing games or fault in PGN: ' + row['job_id'])
        reasons[reason] += 1
        # Native PGN uses the effective clock, after truncation to milliseconds.
        tc = re.fullmatch(r'([0-9]+)/([0-9]+(?:\.[0-9]+)?)', tags.get('TimeControl', ''))
        if not tc or int(tc[1]) != period or Decimal(tc[2]) * 1000 != initial_ms:
            raise ValueError('PGN time control mismatch')
        if (tags.get('White'), tags.get('Black')) != (('candidate', 'base') if key[1] else ('base', 'candidate')):
            raise ValueError('PGN colors disagree with round')
        result = tags['Result']
        if result == '1/2-1/2':
            score = 1
        elif result in ('1-0', '0-1'):
            score = 2 if (result == '1-0') == key[1] else 0
        else:
            raise ValueError('unscored PGN game')
        wdl[2 - score] += 1
        points[key[0]] += score
        banks[key] = {'white': initial_ms, 'black': initial_ms}
    for score in points.values():
        bins[score] += 1
    if wdl != row['wdl'] or bins != row['pair_counts'] or len(pgn_games) != row['games']:
        raise ValueError('PGN and ledger results disagree')

    openings = set()
    for pair in range(row['pairs']):
        first, second = pgn_games[pair, True], pgn_games[pair, False]
        if (first.fen, first.book_moves) != (second.fen, second.book_moves):
            raise ValueError(f'PGN opening differs between colors for pair {pair + 1}')
        opening = opening_key(first)
        if opening in seen_openings or opening in openings:
            raise ValueError(f'repeated control opening in {row["job_id"]}, pair {pair + 1}')
        openings.add(opening)

    renewals, searches = 0, 0
    clock_fields = ('move', 'movestogo', 'allotted_ms', 'white_ms', 'black_ms',
                    'elapsed_ms', 'remaining_ms', 'renewal_ms', 'after_ms')
    with gzip.open(trace_path, 'rt') as stream:
        for line in stream:
            c = json.loads(line)
            if (not isinstance(c, dict) or type(c.get('pair')) is not int or
                    type(c.get('new_is_white')) is not bool or
                    any(type(c.get(field)) is not int for field in clock_fields) or
                    c.get('side') not in ('white', 'black')):
                raise ValueError('invalid clock trace: ' + str(c))
            key = (c['pair'], c['new_is_white'])
            side, move = c['side'], c['move']
            game = pgn_games.get(key)
            if not game or not game.searches or game.searches.popleft() != (side, move):
                raise ValueError('clock trace does not match next searched PGN ply: ' + str(c))
            state = banks[key]
            if (c.get('flag') is not False or c.get('error', '') != '' or
                    c['allotted_ms'] != initial_ms or c['white_ms'] != state['white'] or
                    c['black_ms'] != state['black'] or
                    c['movestogo'] != period - (move - 1) % period or
                    c['elapsed_ms'] < 0 or
                    c['remaining_ms'] != state[side] - c['elapsed_ms'] or
                    c['remaining_ms'] < -300 or
                    c['renewal_ms'] != (initial_ms if move % period == 0 else 0) or
                    c['after_ms'] != c['remaining_ms'] + c['renewal_ms']):
                raise ValueError('invalid clock trace: ' + str(c))
            state[side] = c['after_ms']
            renewals += bool(c['renewal_ms'])
            searches += 1
    for (pair, new_is_white), game in pgn_games.items():
        if game.searches:
            raise ValueError(f'clock trace missing searched PGN plies for round {pair + 1}.{1 if new_is_white else 2}')
    seen_openings.update(openings)
    return BatchAudit(pgn_path, trace_path, pgn, reasons, searches, renewals)


def paired_score_interval(bins):
    n = sum(bins)
    mean = sum(i * count / 2 for i, count in enumerate(bins)) / max(n, 1)
    variance = sum(count * (i / 2 - mean)**2 for i, count in enumerate(bins)) / max(n - 1, 1)
    radius = 1.96 * math.sqrt(variance / max(n, 1))
    return [(mean - radius) / 2, (mean + radius) / 2]


def audit(ledger, harness, expected_games):
    if __package__:
        from .match_queue import rows, sha
    else:
        from match_queue import rows, sha

    entries = rows(ledger)
    if not entries:
        raise ValueError('no completed control batches')
    harness_hash = sha(harness)
    bins, wdl = [0] * 5, [0] * 3
    pgn_parts, inputs = [], []
    reasons = Counter()
    renewals, searches = 0, 0
    reference = entries[0]['recipe']['base']
    reference_binary = entries[0]['binary_hash']['base']
    check_crash_log(reference['binary'])
    seen_openings = set()
    for row in entries:
        recipe = row['recipe']
        if (row['verdict'] == 'ERROR' or row['faults'] or row['orphan_games'] or
                recipe.get('kind') != 'aa-control' or recipe['base'] != reference or
                recipe['candidate'] != reference or row['time_control'] != '40/30' or
                row['harness_hash'] != harness_hash or
                row['games'] != recipe['min_games'] or row['games'] != recipe['max_games'] or
                any(v != reference_binary for v in row['binary_hash'].values())):
            raise ValueError('failed or mismatched control: ' + row['job_id'])
        options = reference['options']
        if 'Threads=1' not in options or 'Hash=256' not in options or 'h768' not in reference['net']['path']:
            raise ValueError('expected H768, Threads=1, Hash=256')
        if sha(Path(reference['binary'])) != reference_binary:
            raise ValueError('engine binary changed')
        batch = audit_batch(row, seen_openings)
        reasons.update(batch.terminations)
        renewals += batch.renewals
        searches += batch.searches
        inputs.append(dict(job=row['job_id'], pgn_sha256=sha(batch.pgn_path),
                           trace_sha256=sha(batch.trace_path), harness_hash=row['harness_hash']))
        pgn_parts.append(batch.pgn)
        bins = [a+b for a,b in zip(bins,row['pair_counts'])]
        wdl = [a+b for a,b in zip(wdl,row['wdl'])]
    n = sum(bins)
    interval = paired_score_interval(bins)
    games = sum(wdl)
    passed = n > 0 and games == expected_games and 2*n == games and interval[0] <= .5 <= interval[1]
    def elo(score):
        score = max(1e-9, min(1-1e-9, score))
        return 400 * math.log10(score / (1-score))
    report = dict(status='PASS' if passed else ('PARTIAL' if games < expected_games else 'FAIL'),
                  games=games, expected_games=expected_games, pairs=n, wdl=wdl,
                  pair_counts=bins, time_control='40/30', threads=1, hash_mb=256,
                  net=reference['net'], harness_hash=harness_hash, binary_hash=reference_binary,
                  source_hash=reference['source_hash'], time_losses=0, illegal_moves=0,
                  crashes=0, terminations=dict(reasons), searches=searches, renewals=renewals,
                  score_95=interval, elo_95=list(map(elo,interval)),
                  confidence_method='normal interval over independent reversed-color pair scores',
                  inputs=inputs)
    return report, '\n'.join(pgn_parts)


def main():
    if __package__:
        from .match_queue import sha
    else:
        from match_queue import sha

    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--ledger', required=True, type=Path)
    p.add_argument('--harness', required=True, type=Path)
    p.add_argument('--output', required=True, type=Path)
    p.add_argument('--pgn', required=True, type=Path)
    p.add_argument('--expected-games', type=int, default=200)
    args = p.parse_args()
    report, pgn = audit(args.ledger, args.harness, args.expected_games)
    args.pgn.write_text(pgn)
    report['pgn_sha256'] = sha(args.pgn)
    report['ledger_sha256'] = sha(args.ledger)
    args.output.write_text(json.dumps(report, indent=2)+'\n')
    print(json.dumps(report))
    if report['status'] != 'PASS':
        raise SystemExit(1)


if __name__ == '__main__':
    main()
