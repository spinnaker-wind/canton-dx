// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package sandbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
)

const maxPortFileBytes = 1 << 20

// errNotRegular: the port-file path is a symlink, FIFO, device or dir.
var errNotRegular = errors.New("sandbox: port file is not a regular file")

// errNotYet: the port file is missing, partial or names no ledgerApi
// yet. The ready-wait keeps polling on it.
var errNotYet = errors.New("sandbox: port file not ready")

// PortFile is what --canton-port-file reported. The S4 evidence run
// named ledger, admin and json only: a subset of the bound ports (ADR 0007).
type PortFile struct {
	LedgerAPI int   // first integer "ledgerApi", depth-first, keys sorted
	All       []int // every integer 1..65535 in the file, sorted, unique
}

// ReadPortFile reads and parses path (capped at 1 MiB). It never follows
// a symlink and never blocks on a FIFO or device: anything but a
// regular file is an error.
func ReadPortFile(path string) (PortFile, error) {
	f, err := openRegular(path)
	if errors.Is(err, os.ErrNotExist) {
		return PortFile{}, errNotYet
	} else if err != nil {
		return PortFile{}, fmt.Errorf("sandbox: port file: %w", err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxPortFileBytes+1))
	if err != nil {
		return PortFile{}, fmt.Errorf("sandbox: port file: %w", err)
	}
	if len(data) > maxPortFileBytes {
		return PortFile{}, fmt.Errorf("sandbox: port file over %d bytes", maxPortFileBytes)
	}
	return ParsePortFile(data)
}

// ParsePortFile parses port-file JSON. Numbers are exact (json.Number),
// so 6865.5 is not a port; booleans and strings are ignored.
func ParsePortFile(data []byte) (PortFile, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return PortFile{}, errNotYet
	}
	pf := PortFile{}
	walkPorts(v, "", &pf, map[int]bool{})
	if pf.LedgerAPI == 0 {
		return PortFile{}, errNotYet
	}
	sort.Ints(pf.All)
	return pf, nil
}

func walkPorts(v any, key string, pf *PortFile, seen map[int]bool) {
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			walkPorts(t[k], k, pf, seen)
		}
	case []any:
		for _, e := range t {
			walkPorts(e, "", pf, seen)
		}
	case json.Number:
		n, err := t.Int64()
		if err != nil || n < 1 || n > 65535 {
			return
		}
		if key == "ledgerApi" && pf.LedgerAPI == 0 {
			pf.LedgerAPI = int(n)
		}
		if !seen[int(n)] {
			seen[int(n)] = true
			pf.All = append(pf.All, int(n))
		}
	}
}
