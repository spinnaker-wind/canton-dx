// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package sandbox

import (
	"errors"
	"strings"
	"testing"
)

func TestRenderParticipantsHOCONAndBootstrap(t *testing.T) {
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
	boot := RenderParticipantsBootstrap(extras, 21003)
	for _, want := range []string{
		"nodes.local.start()",
		"sandbox_p1.synchronizers.connect(\"local\", \"http://127.0.0.1:21003\")",
		"sandbox_p2.synchronizers.connect(\"local\", \"http://127.0.0.1:21003\")",
	} {
		if !strings.Contains(boot, want) {
			t.Errorf("bootstrap missing %q:\n%s", want, boot)
		}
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
