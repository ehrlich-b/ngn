"""Make zero-table and seeded PP_3Wide controls from an NGP2 v2 network."""

import argparse
from hashlib import sha256
from pathlib import Path
import struct
import zlib

import numpy as np

from trainer.ngp2_wire import HEADER, MAGIC, PP3WIDE_VERSION, VERSION, payload_size
from trainer.pp3wide import PP3WIDE_ROWS


def make_controls(source: Path, output: Path):
    v2 = source.read_bytes()
    magic, version, width, kings, kind, psqt, *_ = HEADER.unpack_from(v2)
    if (magic != MAGIC or version != VERSION
            or len(v2) != HEADER.size + payload_size(width, kings, kind, psqt) + 4
            or zlib.crc32(memoryview(v2)[:-4]) != struct.unpack_from("<I", v2, len(v2) - 4)[0]):
        raise ValueError("Expected an NGP2 v2 file with the correct size and CRC")

    # Keep the existing quantized weights byte for byte.
    offset = HEADER.size + (1 + kings * 768) * width * 2
    header = bytearray(v2[:HEADER.size])
    struct.pack_into("<I", header, 4, PP3WIDE_VERSION)
    shape = (PP3WIDE_ROWS, width)
    seed = 20261208
    rng = np.random.default_rng(seed)
    random_weights = rng.integers(-16, 17, shape, dtype=np.int16).astype("<i2", copy=False)
    print(f"PP table {shape}, int16 [-16, 16], seed={seed}, nonzero={np.count_nonzero(random_weights)}")
    print(f"{sha256(v2).hexdigest()}  {len(v2)}  {source}")
    output.mkdir(parents=True, exist_ok=True)
    for label, table in (("Z", np.zeros(shape, dtype="<i2")), ("R", random_weights)):
        body = b"".join((header, memoryview(v2)[HEADER.size:offset],
                         table.tobytes(), memoryview(v2)[offset:-4]))
        data = body + struct.pack("<I", zlib.crc32(body))
        path = output / f"{label}.nnue"
        path.write_bytes(data)
        print(f"{sha256(data).hexdigest()}  {len(data)}  {path}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    make_controls(args.source, args.output)
