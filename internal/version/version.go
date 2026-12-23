// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package version

import (
	"encoding/json"
	"fmt"
	"io"
)

// Version is the cdx version string reported by `cdx version`.
// Local and CI builds leave the default "0.0.0-dev". Release
// builds override it at link time with
// -ldflags "-X github.com/spinnaker-wind/canton-dx/internal/version.Version=<v>".
// The module path in that -X flag is the Go module path (go.mod),
// not the GitHub repo path, and must be kept in sync with go.mod.
var Version = "0.0.0-dev"

// Pinned toolchain versions this build was developed against.
// They must match tooling/versions.env (checked by
// TestPinsMatchVersionsEnv). These are development pins, not a
// runtime check that the machine has those exact binaries
// installed; later slices that launch a sandbox will consult the
// env file or these constants as needed.
const (
	// PinnedSDK is the Daml SDK version this source tree targets.
	PinnedSDK = "3.7.4"
	// PinnedDPM is the Daml Package Manager version this source
	// tree targets.
	PinnedDPM = "1.1.3"
)

// Info is the payload of `cdx version` in both text and JSON form.
// JSON field names are part of the CLI contract; do not rename them
// casually.
type Info struct {
	// Cdx is Version for this binary, including the dev default.
	Cdx string `json:"cdx"`
	// SDKPinned is PinnedSDK (the development pin, not a detected
	// install).
	SDKPinned string `json:"sdkPinned"`
	// DPMPinned is PinnedDPM (the development pin, not a detected
	// install).
	DPMPinned string `json:"dpmPinned"`
}

// Current returns the version info for this binary: the link-time
// (or default) Version and the two compile-time pins. It does not
// inspect the filesystem or the environment.
func Current() Info {
	return Info{Cdx: Version, SDKPinned: PinnedSDK, DPMPinned: PinnedDPM}
}

// Write prints info to w in the given format. "" and "text" write
// one line, "cdx <Cdx> (sdk pin <SDKPinned>, dpm pin <DPMPinned>)".
// "json" writes the Info struct as indented JSON followed by a
// newline (encoding/json Encoder). Any other format is an error
// and writes nothing; the CLI maps that error to InvalidInput.
func Write(w io.Writer, format string, info Info) error {
	switch format {
	case "", "text":
		_, err := fmt.Fprintf(w, "cdx %s (sdk pin %s, dpm pin %s)\n", info.Cdx, info.SDKPinned, info.DPMPinned)
		return err
	case "json":
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(info)
	default:
		return fmt.Errorf("unsupported format %q (want text or json)", format)
	}
}
