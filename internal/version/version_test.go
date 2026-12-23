// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package version

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestWriteFormats(t *testing.T) {
	info := Info{Cdx: "1.2.3", SDKPinned: "3.7.4", DPMPinned: "1.1.3"}

	var text bytes.Buffer
	if err := Write(&text, "text", info); err != nil {
		t.Fatalf("text: %v", err)
	}
	if got, want := text.String(), "cdx 1.2.3 (sdk pin 3.7.4, dpm pin 1.1.3)\n"; got != want {
		t.Errorf("text = %q, want %q", got, want)
	}

	var js bytes.Buffer
	if err := Write(&js, "json", info); err != nil {
		t.Fatalf("json: %v", err)
	}
	var back Info
	if err := json.Unmarshal(js.Bytes(), &back); err != nil {
		t.Fatalf("json round-trip: %v", err)
	}
	if back != info {
		t.Errorf("json round-trip = %+v, want %+v", back, info)
	}

	if err := Write(&bytes.Buffer{}, "yaml", info); err == nil {
		t.Error("expected an error for an unsupported format")
	}
}

// TestPinsMatchVersionsEnv keeps the compiled-in pins in step with tooling/versions.env.
func TestPinsMatchVersionsEnv(t *testing.T) {
	f, err := os.Open("../../tooling/versions.env")
	if err != nil {
		t.Fatalf("open versions.env: %v", err)
	}
	defer func() { _ = f.Close() }()

	env := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if ok {
			env[k] = v
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if env["SDK_VERSION"] != PinnedSDK {
		t.Errorf("SDK_VERSION = %q, PinnedSDK = %q", env["SDK_VERSION"], PinnedSDK)
	}
	if env["DPM_VERSION"] != PinnedDPM {
		t.Errorf("DPM_VERSION = %q, PinnedDPM = %q", env["DPM_VERSION"], PinnedDPM)
	}
}
