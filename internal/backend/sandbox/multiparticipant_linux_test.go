// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package sandbox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRenderParticipantsHOCON(t *testing.T) {
	t.Parallel()
	extras := []ParticipantPorts{
		{Ledger: 22001, Admin: 22002, JSON: 22006},
		{Ledger: 22101, Admin: 22102, JSON: 22106},
	}
	hocon := RenderParticipantsHOCON(extras)
	for _, want := range []string{
		"sandbox_p1 {",
		"sandbox_p2 {",
		"storage.type = memory",
		"user-management-service.enabled = true",
		"address = \"127.0.0.1\"",
		"port = 22001",
		"port = 22002",
		"port = 22006",
		"port = 22101",
		"port = 22102",
		"port = 22106",
	} {
		if !strings.Contains(hocon, want) {
			t.Errorf("HOCON missing %q:\n%s", want, hocon)
		}
	}
}

func TestStartMultiParticipantPassesConfigWithoutBootstrap(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	argsOut := filepath.Join(dir, "args.txt")
	fake := filepath.Join(dir, "fake-dpm")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$@\" > " + argsOut + "\n" +
		"echo 'Error: fake early exit' >&2\n" +
		"exit 1\n"
	if err := os.WriteFile(fake, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	base, err := BlockAt(23000)
	if err != nil {
		t.Fatal(err)
	}
	_, startErr := Start(context.Background(), Config{
		Name:         "mp-args",
		DPM:          fake,
		Dir:          dir,
		Ports:        base,
		ReadyTimeout: 5 * time.Second,
		ExtraParticipants: []ParticipantPorts{
			{Ledger: 23100, Admin: 23101, JSON: 23105},
		},
	})
	if !errors.Is(startErr, ErrExitedEarly) {
		t.Fatalf("Start err = %v, want ErrExitedEarly", startErr)
	}
	if !strings.Contains(startErr.Error(), "Error: fake early exit") {
		t.Errorf("Start err missing first error line: %v", startErr)
	}
	raw, err := os.ReadFile(argsOut)
	if err != nil {
		t.Fatalf("read args: %v", err)
	}
	got := string(raw)
	if !strings.Contains(got, "-c\n") || !strings.Contains(got, "participants.conf") {
		t.Errorf("dpm args missing -c <participants.conf>:\n%s", got)
	}
	if strings.Contains(got, "--bootstrap") {
		t.Errorf("dpm args must not pass --bootstrap to dpm sandbox:\n%s", got)
	}
}

func TestConfigValidateExtraParticipants(t *testing.T) {
	t.Parallel()
	base, err := BlockAt(21000)
	if err != nil {
		t.Fatal(err)
	}
	valid := Config{
		Name:  "mp-ok",
		DPM:   "/usr/bin/true",
		Ports: base,
		ExtraParticipants: []ParticipantPorts{
			{Ledger: 21100, Admin: 21101, JSON: 21105},
		},
	}
	if err := valid.normalize(); err != nil {
		t.Fatalf("valid extra participant config rejected: %v", err)
	}
	if len(valid.allPorts()) != BlockSize+3 {
		t.Fatalf("allPorts len = %d, want %d", len(valid.allPorts()), BlockSize+3)
	}

	// Overlapping port with primary block must fail closed with ErrPorts.
	overlap := valid
	overlap.ExtraParticipants = []ParticipantPorts{
		{Ledger: base.JSON, Admin: 21101, JSON: 21105},
	}
	if err := overlap.normalize(); !errors.Is(err, ErrPorts) {
		t.Fatalf("overlap err = %v, want ErrPorts", err)
	}

	// Exceeding MaxExtraParticipants must fail closed with ErrConfig.
	tooMany := valid
	tooMany.ExtraParticipants = []ParticipantPorts{
		{Ledger: 21100, Admin: 21101, JSON: 21105},
		{Ledger: 21200, Admin: 21201, JSON: 21205},
		{Ledger: 21300, Admin: 21301, JSON: 21305},
		{Ledger: 21400, Admin: 21401, JSON: 21405},
	}
	if err := tooMany.normalize(); !errors.Is(err, ErrConfig) {
		t.Fatalf("tooMany err = %v, want ErrConfig", err)
	}
}
