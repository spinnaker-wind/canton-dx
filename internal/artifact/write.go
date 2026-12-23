// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package artifact

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"github.com/spinnaker-wind/canton-dx/internal/safeio"
)

// Write encodes r as deterministic JSON (indent two spaces, no HTML
// escaping, trailing newline). It does not normalize; call Normalize
// first for a golden-stable view.
//
// Write refuses, and writes nothing to w, a report whose Meta.Backend or
// Meta.EvidenceClass is empty, or whose Meta.Tier is not T1, T2 or T3
// (ErrBackendRequired, ErrTierRequired, ErrEvidenceClassRequired; issue
// #139). A report with valid Meta and empty Parties, Steps and
// Assertions still encodes. The same holds for WriteNormalized,
// WriteFile and WriteNormalizedFile, which all end here.
func Write(w io.Writer, r Report) error {
	r = prepare(r)
	if err := checkCaps(r); err != nil {
		return err
	}
	if err := checkTeardown(r); err != nil {
		return err
	}
	// The meta check runs on the caller's values first, so a rejected
	// value is never rewritten into an accepted one by sanitizing, and
	// again on the sanitized copy below (see checkMeta).
	if err := checkMeta(r); err != nil {
		return err
	}
	var err error
	r, err = sanitizeReport(r)
	if err != nil {
		return err
	}
	if err := checkMeta(r); err != nil {
		return err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(r); err != nil {
		return err
	}
	// Encoder already writes a trailing newline.
	if buf.Len() > MaxWriteBytes {
		return fmt.Errorf("%w: encoded %d bytes (max %d)", safeio.ErrTooLarge, buf.Len(), MaxWriteBytes)
	}
	_, err = w.Write(buf.Bytes())
	return err
}

// WriteNormalized writes Normalize(r). Two calls with the same
// logical report are byte-identical.
func WriteNormalized(w io.Writer, r Report) error {
	n, err := Normalize(r)
	if err != nil {
		return err
	}
	return Write(w, n)
}

// WriteFile writes the (non-normalized) report to path using safeio.
// The output directory must be trusted; the path must never come from
// a scenario file (see docs/output-paths.md).
func WriteFile(path string, r Report) error {
	var buf bytes.Buffer
	if err := Write(&buf, r); err != nil {
		return err
	}
	return safeio.WriteFile(path, buf.Bytes())
}

// WriteNormalizedFile writes the normalized view to path using safeio.
// The output directory must be trusted; the path must never come from
// a scenario file (see docs/output-paths.md).
func WriteNormalizedFile(path string, r Report) error {
	var buf bytes.Buffer
	if err := WriteNormalized(&buf, r); err != nil {
		return err
	}
	return safeio.WriteFile(path, buf.Bytes())
}
