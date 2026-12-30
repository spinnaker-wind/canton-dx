// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package darinit

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
)

// zipDAR wraps one DALF payload and a manifest in an in-memory DAR.
func zipDAR(t *testing.T, dalf []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range map[string][]byte{
		"META-INF/MANIFEST.MF": []byte("Manifest-Version: 1.0\nName: bomb\nMain-Dalf: main.dalf\n"),
		"main.dalf":            dalf,
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func ld(b []byte, num protowire.Number, v []byte) []byte {
	b = protowire.AppendTag(b, num, protowire.BytesType)
	return protowire.AppendBytes(b, v)
}

func vi(b []byte, num protowire.Number, v uint64) []byte {
	b = protowire.AppendTag(b, num, protowire.VarintType)
	return protowire.AppendVarint(b, v)
}

// bombPackage builds an LF 2 package:
//
//	strings: "bomb" (index 0), "0.1.0" (1), big (2, bigLen bytes of 'A'), "M" (3), "T" (4)
//	dotted names: 0 = "bomb", 1 = "0.1.0", 2 = "M", 3 = "T",
//	  then extra dotted names, each repeating the big string refs times (packed).
//	one module M with template T.
func bombPackage(bigLen, refs, extra int, interfaces int, version string) []byte {
	var pkg []byte
	var mod []byte
	mod = vi(mod, 1, 2)
	var tpl []byte
	tpl = vi(tpl, 1, 3)
	mod = ld(mod, 6, tpl)
	for i := 0; i < interfaces; i++ {
		var ifc []byte
		ifc = vi(ifc, 2, 2)
		mod = ld(mod, 8, ifc)
	}
	pkg = ld(pkg, 1, mod)
	for _, s := range []string{"bomb", version, strings.Repeat("A", bigLen), "M", "T"} {
		pkg = ld(pkg, 2, []byte(s))
	}
	for _, idx := range []uint64{0, 1, 3, 4} {
		pkg = ld(pkg, 3, vi(nil, 1, idx))
	}
	for i := 0; i < extra; i++ {
		var packed []byte
		for j := 0; j < refs; j++ {
			packed = protowire.AppendVarint(packed, 2)
		}
		pkg = ld(pkg, 3, ld(nil, 1, packed))
	}
	var meta []byte
	meta = vi(meta, 1, 0)
	meta = vi(meta, 2, 1)
	pkg = ld(pkg, 4, meta)

	payload := ld(nil, 3, []byte("3"))
	payload = ld(payload, 4, pkg)
	return ld(nil, 3, payload)
}

func TestDottedNameExpansionBombRejected(t *testing.T) {
	// Sentinel probe shape: one 512 KiB interned string repeated 200,000 times.
	dar := zipDAR(t, bombPackage(512<<10, 200000, 1, 0, "0.1.0"))
	_, err := InspectDARBytes(dar, "bomb")
	if !errors.Is(err, ErrInvalidDAR) {
		t.Fatalf("err = %v, want ErrInvalidDAR", err)
	}
}

func TestDottedNameAggregateBudget(t *testing.T) {
	// Each extra name expands to just under MaxDottedNameBytes, but many of
	// them together exceed MaxExpandedNameBytes.
	refs := (MaxDottedNameBytes - 100) / 101
	extra := MaxExpandedNameBytes/(refs*101) + 20
	dar := zipDAR(t, bombPackage(100, refs, extra, 0, "0.1.0"))
	_, err := InspectDARBytes(dar, "bomb")
	if !errors.Is(err, ErrInvalidDAR) || !strings.Contains(err.Error(), "total limit") {
		t.Fatalf("err = %v, want aggregate limit ErrInvalidDAR", err)
	}
}

func TestTooManyInterfacesRejected(t *testing.T) {
	dar := zipDAR(t, bombPackage(1, 0, 0, MaxInterfaces+1, "0.1.0"))
	_, err := InspectDARBytes(dar, "bomb")
	if !errors.Is(err, ErrInvalidDAR) || !strings.Contains(err.Error(), "interfaces") {
		t.Fatalf("err = %v, want interfaces limit", err)
	}
}

func TestPackageVersionAllowlist(t *testing.T) {
	for _, ver := range []string{"0.1.0\nname: injected", "0.1.0\n::error::x", "a b", ""} {
		sum, err := InspectDARBytes(zipDAR(t, bombPackage(1, 0, 0, 0, ver)), "bomb")
		if err != nil {
			t.Fatalf("version %q: %v", ver, err)
		}
		if sum.PackageVersion != "" {
			t.Errorf("version %q kept as %q, want dropped", ver, sum.PackageVersion)
		}
	}
	sum, err := InspectDARBytes(zipDAR(t, bombPackage(1, 0, 0, 0, "1.2.3-rc1")), "bomb")
	if err != nil || sum.PackageVersion != "1.2.3-rc1" {
		t.Fatalf("valid version: %v %q", err, sum.PackageVersion)
	}
}

func TestWriteScenarioRefusesDotDotAndSymlinkParent(t *testing.T) {
	dir := t.TempDir()
	err := WriteScenario(dir+"/../x.scenario.yaml", []byte("x"))
	if !errors.Is(err, ErrInvalidOutputPath) {
		t.Errorf("dot-dot: err = %v, want ErrInvalidOutputPath", err)
	}
	real := filepath.Join(dir, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	err = WriteScenario(filepath.Join(link, "y.scenario.yaml"), []byte("x"))
	if !errors.Is(err, ErrInvalidOutputPath) {
		t.Errorf("symlink parent: err = %v, want ErrInvalidOutputPath", err)
	}
	if _, err := os.Lstat(filepath.Join(real, "y.scenario.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("file was created through the symlink")
	}
}
