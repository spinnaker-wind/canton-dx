#!/usr/bin/env python3
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
"""Filter sandbox log tails written to CI logs.

Drops C0 controls except tab and newline, DEL, C1 (U+0080–U+009F),
and U+FFFD. Input is decoded as UTF-8 with errors='replace', so
invalid bytes become U+FFFD and are then dropped. Raw 0x80–0x9F
bytes are not deleted from the byte stream: those values are UTF-8
continuation bytes and must be left to the decoder.
"""

from __future__ import annotations

import sys


def keep(ch: str) -> bool:
    o = ord(ch)
    if ch in "\t\n":
        return True
    if o <= 0x1F or o == 0x7F or 0x80 <= o <= 0x9F or o == 0xFFFD:
        return False
    return True


def filter_bytes(data: bytes) -> bytes:
    text = data.decode("utf-8", errors="replace")
    return "".join(c for c in text if keep(c)).encode("utf-8")


def main() -> None:
    sys.stdout.buffer.write(filter_bytes(sys.stdin.buffer.read()))


if __name__ == "__main__":
    main()
