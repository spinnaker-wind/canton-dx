// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"

	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

func makeTestDAR(t *testing.T, pkg, mod, tpl string) []byte {
	t.Helper()
	strs := []string{pkg, "0.1.0", mod, tpl, "owner"}
	var prim []byte
	prim = protowire.AppendTag(prim, 1, protowire.VarintType)
	prim = protowire.AppendVarint(prim, 6) // LF 2.x PARTY
	var typ []byte
	typ = protowire.AppendTag(typ, 3, protowire.BytesType)
	typ = protowire.AppendBytes(typ, prim)
	var fwt []byte
	fwt = protowire.AppendTag(fwt, 3, protowire.VarintType)
	fwt = protowire.AppendVarint(fwt, 4)
	fwt = protowire.AppendTag(fwt, 2, protowire.BytesType)
	fwt = protowire.AppendBytes(fwt, typ)
	var rec []byte
	rec = protowire.AppendTag(rec, 1, protowire.BytesType)
	rec = protowire.AppendBytes(rec, fwt)
	var ddt []byte
	ddt = protowire.AppendTag(ddt, 2, protowire.VarintType)
	ddt = protowire.AppendVarint(ddt, 1)
	ddt = protowire.AppendTag(ddt, 5, protowire.BytesType)
	ddt = protowire.AppendBytes(ddt, rec)
	var tplMsg []byte
	tplMsg = protowire.AppendTag(tplMsg, 1, protowire.VarintType)
	tplMsg = protowire.AppendVarint(tplMsg, 1)
	var modMsg []byte
	modMsg = protowire.AppendTag(modMsg, 1, protowire.VarintType)
	modMsg = protowire.AppendVarint(modMsg, 0)
	modMsg = protowire.AppendTag(modMsg, 4, protowire.BytesType)
	modMsg = protowire.AppendBytes(modMsg, ddt)
	modMsg = protowire.AppendTag(modMsg, 6, protowire.BytesType)
	modMsg = protowire.AppendBytes(modMsg, tplMsg)
	var meta []byte
	meta = protowire.AppendTag(meta, 1, protowire.VarintType)
	meta = protowire.AppendVarint(meta, 0)
	meta = protowire.AppendTag(meta, 2, protowire.VarintType)
	meta = protowire.AppendVarint(meta, 1)
	var pkgMsg []byte
	pkgMsg = protowire.AppendTag(pkgMsg, 1, protowire.BytesType)
	pkgMsg = protowire.AppendBytes(pkgMsg, modMsg)
	for _, s := range strs {
		pkgMsg = protowire.AppendTag(pkgMsg, 2, protowire.BytesType)
		pkgMsg = protowire.AppendString(pkgMsg, s)
	}
	for _, si := range []uint64{2, 3} {
		var dn []byte
		dn = protowire.AppendTag(dn, 1, protowire.VarintType)
		dn = protowire.AppendVarint(dn, si)
		pkgMsg = protowire.AppendTag(pkgMsg, 3, protowire.BytesType)
		pkgMsg = protowire.AppendBytes(pkgMsg, dn)
	}
	pkgMsg = protowire.AppendTag(pkgMsg, 4, protowire.BytesType)
	pkgMsg = protowire.AppendBytes(pkgMsg, meta)
	var payload []byte
	payload = protowire.AppendTag(payload, 4, protowire.BytesType)
	payload = protowire.AppendBytes(payload, pkgMsg)
	var arch []byte
	arch = protowire.AppendTag(arch, 3, protowire.BytesType)
	arch = protowire.AppendBytes(arch, payload)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	mf, _ := zw.Create("META-INF/MANIFEST.MF")
	_, _ = mf.Write([]byte("Manifest-Version: 1.0\nName: " + pkg + "\nMain-Dalf: main.dalf\n"))
	df, _ := zw.Create("main.dalf")
	_, _ = df.Write(arch)
	_ = zw.Close()
	return buf.Bytes()
}

func TestInitCmdGeneratesValidScenarioAndNeverOverwrites(t *testing.T) {
	proj := t.TempDir()
	if err := os.WriteFile(filepath.Join(proj, "daml.yaml"), []byte("sdk-version: 3.7.4\nname: demo\nversion: 0.1.0\nsource: daml\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dist := filepath.Join(proj, ".daml", "dist")
	if err := os.MkdirAll(dist, 0o755); err != nil {
		t.Fatal(err)
	}
	darPath := filepath.Join(dist, "demo-0.1.0.dar")
	if err := os.WriteFile(darPath, makeTestDAR(t, "demo", "Iou", "Iou"), 0o600); err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(proj, "demo.scenario.yaml")
	code, out, errs := cmdRun("init", "--out", outPath, darPath)
	if code != 0 || errs != "" || !strings.Contains(out, "wrote ") {
		t.Fatalf("first init: code=%d out=%q errs=%q", code, out, errs)
	}
	// Second run must refuse to overwrite.
	code2, _, errs2 := cmdRun("init", "--out", outPath, darPath)
	if code2 != 4 || !strings.Contains(errs2, "already exists") {
		t.Fatalf("second init: code=%d errs=%q, want 4 + already exists", code2, errs2)
	}
	// Generated file must pass scenario.LoadFile + Validate.
	doc, err := scenario.LoadFile(proj, "demo.scenario.yaml", scenario.YAMLLoader{})
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if err := scenario.Validate(*doc, proj); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestInitHelpUnder72Cols(t *testing.T) {
	code, out, errs := cmdRun("init", "--help")
	if code != 0 || errs != "" || !strings.Contains(out, "usage: cdx init") {
		t.Fatalf("help: code=%d out=%q errs=%q", code, out, errs)
	}
	for _, line := range strings.Split(initHelp, "\n") {
		if len([]rune(line)) > 72 && !strings.HasPrefix(line, "  cdx init ") {
			t.Errorf("init help line over 72 columns: %q", line)
		}
	}
}
