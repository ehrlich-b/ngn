"""NGNP1 board identity and incremental counts for a growing set of shards."""

from pathlib import Path


RECORD_BYTES = 32
BLOCK_BYTES = 65536 * RECORD_BYTES


def board_key(record):
    # Occupancy and packed pieces, followed by the side to move.
    return record[:24] + record[27:28]


def shard_records(stream, remaining=None):
    while remaining is None or remaining:
        block = stream.read(BLOCK_BYTES if remaining is None else min(BLOCK_BYTES, remaining))
        if not block:
            if remaining:
                raise ValueError(f"Shard shrank while reading: {stream.name}")
            return
        if len(block) % RECORD_BYTES:
            raise ValueError(f"Partial NGNP1 record: {stream.name}")
        if remaining is not None:
            remaining -= len(block)
        for offset in range(0, len(block), RECORD_BYTES):
            yield block[offset:offset + RECORD_BYTES]


class BoardCounter:
    def __init__(self):
        self.offsets = {}
        self.keys = set()
        self.records = 0

    def update(self, root):
        sizes = {path: path.stat().st_size // RECORD_BYTES * RECORD_BYTES
                 for path in Path(root).rglob("*.ngnp")}
        if any(sizes.get(path, -1) < offset for path, offset in self.offsets.items()):
            raise ValueError("NGNP1 shard removed or truncated during generation")
        for path, end in sizes.items():
            offset = self.offsets.get(path, 0)
            if end == offset:
                continue
            with path.open("rb") as stream:
                stream.seek(offset)
                self.keys.update(board_key(record) for record in shard_records(stream, end - offset))
            self.offsets[path] = end
            self.records += (end - offset) // RECORD_BYTES
        return len(self.keys)
