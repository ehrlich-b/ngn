#!/usr/bin/env python3
"""Widen an NGNN3 integer net with zero lanes, preserving its function."""

import argparse
from hashlib import sha256
from pathlib import Path
import os
import struct
from tempfile import NamedTemporaryFile
from zlib import crc32


HEADER = struct.Struct("<4s7I64s")
U32 = struct.Struct("<I")
FEATURES = 768


def pad_ngnn3(source: bytes, hidden: int) -> bytes:
    if len(source) < HEADER.size:
        raise ValueError("truncated NGNN3 header")
    magic, version, old_hidden, king_buckets, buckets, qa, qb, scale, king_map = (
        HEADER.unpack_from(source)
    )
    if (magic, version) != (b"NGN3", 3):
        raise ValueError("expected NGNN3 magic and version")
    if not 16 <= old_hidden <= 2048 or old_hidden % 16:
        raise ValueError("invalid source width")
    if not old_hidden < hidden <= 2048 or hidden % 16:
        raise ValueError("target width must be a multiple of 16 above the source width, at most 2048")
    if not 1 <= king_buckets <= 8 or buckets not in (1, 2, 4, 8) or max(king_map) >= king_buckets:
        raise ValueError("invalid NGNN3 bucket layout")
    if (qa, qb, scale) != (255, 64, 400):
        raise ValueError("invalid NGNN3 quantization constants")

    # Int16 rows are feature-transformer weights, one transformer bias,
    # then two separate perspective rows in each output bucket.
    rows = king_buckets * FEATURES + 1 + buckets * 2
    old_stride, new_stride = old_hidden * 2, hidden * 2
    bias_bytes = buckets * 4
    if len(source) != HEADER.size + rows * old_stride + bias_bytes + U32.size:
        raise ValueError("invalid NGNN3 file size")
    payload = memoryview(source)[:-U32.size]
    if crc32(payload) != U32.unpack_from(source, len(payload))[0]:
        raise ValueError("NGNN3 CRC mismatch")

    output = bytearray(HEADER.size + rows * new_stride + bias_bytes + U32.size)
    output[:HEADER.size] = payload[:HEADER.size]
    U32.pack_into(output, 8, hidden)
    for row in range(rows):
        src = HEADER.size + row * old_stride
        dst = HEADER.size + row * new_stride
        output[dst:dst + old_stride] = payload[src:src + old_stride]
    # Output biases are int32 scalars and do not depend on the width.
    dst = HEADER.size + rows * new_stride
    output[dst:dst + bias_bytes] = payload[-bias_bytes:]
    U32.pack_into(output, len(output) - U32.size, crc32(memoryview(output)[:-U32.size]))
    return bytes(output)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path)
    parser.add_argument("output", type=Path, help="new output file")
    parser.add_argument("--hidden", type=int, default=1280)
    args = parser.parse_args()
    try:
        output = pad_ngnn3(args.source.read_bytes(), args.hidden)
        # Publish only after writing the complete file and never clobber a path.
        with NamedTemporaryFile(dir=args.output.parent) as file:
            file.write(output)
            file.flush()
            os.link(file.name, args.output)
    except (OSError, ValueError) as exc:
        parser.error(str(exc))
    checksum = U32.unpack_from(output, len(output) - U32.size)[0]
    print(f"NGNN3 H{args.hidden} bytes={len(output)} crc32={checksum:08x} "
          f"sha256={sha256(output).hexdigest()} {args.output}")


if __name__ == "__main__":
    main()
