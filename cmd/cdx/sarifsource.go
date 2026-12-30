// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"

	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// capturingScenarioLoader wraps the scenario loader and keeps a copy
// of the bytes that the confined, size-capped scenario loader parsed.
// runTest uses those bytes to locate SARIF and annotation results.
type capturingScenarioLoader struct {
	// Loader is the wrapped loader that parses the scenario.
	scenario.Loader
	// src is a copy of the bytes given to the wrapped loader.
	src []byte
}

// Parse saves a copy of data and delegates parsing to the wrapped
// loader. data comes only from scenario.LoadFile, which confines the
// path and enforces scenario.MaxScenarioBytes.
func (c *capturingScenarioLoader) Parse(data []byte) (*scenario.Document, error) {
	c.src = bytes.Clone(data)
	return c.Loader.Parse(data)
}
