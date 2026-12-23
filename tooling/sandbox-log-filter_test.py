#!/usr/bin/env python3
# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
"""Tests for tooling/sandbox-log-filter.py. No SDK required."""

from __future__ import annotations

import importlib.util
import pathlib
import unittest

_FILTER = pathlib.Path(__file__).resolve().parent / "sandbox-log-filter.py"
_spec = importlib.util.spec_from_file_location("sandbox_log_filter", _FILTER)
filt = importlib.util.module_from_spec(_spec)
assert _spec.loader is not None
_spec.loader.exec_module(filt)


class FilterTests(unittest.TestCase):
    def test_strips_c0_del_keeps_tab_newline(self) -> None:
        raw = b"ok\x1b[31m\x00\r\x07\tkeep\n\x7f"
        self.assertEqual(filt.filter_bytes(raw), b"ok[31m\tkeep\n")

    def test_strips_utf8_c1_including_csi(self) -> None:
        raw = "pre\u009Bpost\n".encode("utf-8")
        self.assertEqual(filt.filter_bytes(raw), b"prepost\n")

    def test_keeps_utf8_continuation_in_u0800(self) -> None:
        # U+0800 is E0 A0 80; the trailing 0x80 must not be stripped as a raw byte.
        raw = "x\u0800y\n".encode("utf-8")
        self.assertEqual(raw, b"x\xe0\xa0\x80y\n")
        self.assertEqual(filt.filter_bytes(raw), raw)

    def test_keeps_latin1_supplement_and_nbsp(self) -> None:
        raw = "caf\u00e9 \u00a9\u00a0z\n".encode("utf-8")
        self.assertEqual(filt.filter_bytes(raw), raw)

    def test_replace_then_drop_fffd_and_invalid_utf8(self) -> None:
        raw = b"a\xffb\xef\xbf\xbdc"  # invalid byte + encoded U+FFFD
        self.assertEqual(filt.filter_bytes(raw), b"abc")

    def test_empty(self) -> None:
        self.assertEqual(filt.filter_bytes(b""), b"")


if __name__ == "__main__":
    unittest.main()
