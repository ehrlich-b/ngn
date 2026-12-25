"""Export deterministic NGP2 fixtures and score the supplied FENs with the trainer."""

import argparse
from pathlib import Path
import struct
import zlib

import numpy as np

from trainer.king_buckets import load_map
from trainer.ngnp import parse_fen
from trainer.ngp2_refeval import NGP2Network
from trainer.ngp2_wire import AFFINE, STACK, export_ngp2, layer_shapes, scales, widths


def make_fixture(path, width, kind, extreme=False):
    rng = np.random.default_rng(10957 + width + kind)
    if extreme:
        # All mirrored squares have distinct buckets (and unused right-half
        # entries differ). Alternating lanes clamp at both ends of the FT.
        king_map = tuple(rank * 4 + min(file, 7-file) for rank in range(8) for file in range(8))
        kings = 32
    else:
        king_map = load_map("kb16", 32)
        kings = 16
    rows = kings * 768
    if extreme:
        ft = np.broadcast_to(np.resize([32767, -32768, 32767, 81, 3, 0, 20, 41],
                                      width), (rows, width))
        bias = np.resize([32767, -32768, 420, -65, 170, 200, -1, 254], width)
    else:
        ft = rng.integers(-32, 33, size=(rows, width), dtype=np.int16)
        bias = rng.integers(-150, 260, size=width, dtype=np.int16)
    state = {
        "ngp2_head_kind": np.array(kind),
        "king_map": king_map,
        "w1": ft.astype(np.float32) / 254,
        "b1": bias.astype(np.float32) / 254,
    }
    if not extreme or kind == STACK:
        psqt = rng.integers(-500, 501, size=(rows, 8), dtype=np.int32)
        if extreme:
            psqt[0, 0], psqt[1, 0] = -10000000, 10000000
        else:
            # Material-shaped PSQT keeps the fixed-node smoke games realistic.
            values = np.array([100, 320, 330, 500, 950, 0], dtype=np.int32)
            by_piece = np.repeat(np.concatenate((values, -values)), 64)
            psqt += np.tile(by_piece, kings)[:, None]*64
        state["psqt"] = psqt.astype(np.float64) / 25600

    layout = widths(kind, width)
    for layer, ((inputs, outputs), (wq, bq)) in enumerate(zip(layer_shapes(layout), scales(kind, layout))):
        lo, hi = (-32768, 32768) if kind == AFFINE else (-128, 128)
        if not extreme:
            lo, hi = (-93, 94) if kind == AFFINE else (-32, 33)
        weights = rng.integers(lo, hi, size=(8, outputs, inputs), dtype=np.int16)
        if extreme:
            weights[..., :4] = [lo, lo, hi-1, hi-1]
        state[f"head_weights.{layer}"] = weights.astype(np.float64) / wq
        bias = rng.integers(-600, 601, size=(8, outputs))
        if kind == STACK and layer == 0:
            bias[:, :4] = [8128, -8128, 4040, 64]
            bias[:, 15] = [-33001, 55001, -991, 4097, 123, 555, 11, -33]
        state[f"head_biases.{layer}"] = bias.astype(np.float64) / bq
    if kind == STACK:
        state["skip_weight"] = np.array([-17001, 14001, 999, -763, -431, 871, -1991, 193]) / 64
    data, _ = export_ngp2(state)
    path.write_bytes(data)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path)
    parser.add_argument("--positions", type=Path)
    parser.add_argument("--timing", action="store_true")
    args = parser.parse_args()
    args.directory.mkdir(parents=True, exist_ok=True)
    cases = [(64, AFFINE, False), (64, STACK, False), (1024, AFFINE, False),
             (1024, STACK, False), (64, AFFINE, True), (64, STACK, True)]
    if args.timing:
        cases = [(1024, STACK, False), (1280, STACK, False)]
    positions = [parse_fen(line) for line in args.positions.read_text().splitlines()] if args.positions else []
    for width, kind, extreme in cases:
        path = args.directory / f"h{width}-head{kind}{'-extreme' if extreme else ''}.nnue"
        make_fixture(path, width, kind, extreme)
        print(f"Exported {path.name}: H{width}, head {kind}, extreme={extreme}", flush=True)
        if not positions:
            continue
        net = NGP2Network(path)
        scores = [net.evaluate(position) for position in positions]
        path.with_suffix(".cp").write_text("".join(f"{score}\n" for score in scores))
        if (width, kind, extreme) == (64, AFFINE, False):
            data = bytearray(path.read_bytes())
            # Toggle the high byte of the first input weight in bucket zero.
            offset = 96 + (16*768+1)*width*2 + 16*768*8*4 + 4
            data[offset+1] ^= 0x40
            struct.pack_into("<I", data, len(data)-4, zlib.crc32(memoryview(data)[:-4]))
            control = path.with_name("mutated-weight.nnue")
            control.write_bytes(data)
            mutant = NGP2Network(control)
            diffs = [abs(score-mutant.evaluate(p)) for p, score in zip(positions, scores)]
            assert max(diffs) > 0
            print(f"Single-byte weight control: {sum(d != 0 for d in diffs)} differences, max {max(diffs)} cp",
                  flush=True)


if __name__ == "__main__":
    main()
