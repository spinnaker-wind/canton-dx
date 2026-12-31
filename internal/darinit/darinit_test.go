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

	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

type synthField struct {
	name    string
	builtin uint64 // LF 2.x BuiltinType enum (6=PARTY, 7=TEXT, 2=INT64, 8=CONTRACT_ID->Other)
}

func makeSynthLF2DAR(t *testing.T, pkg, ver, mod, tpl string, fields []synthField, choices []string, iface string) []byte {
	t.Helper()
	strs := []string{pkg, ver, mod, tpl}
	strIdx := func(s string) uint64 {
		for i, existing := range strs {
			if existing == s {
				return uint64(i)
			}
		}
		strs = append(strs, s)
		return uint64(len(strs) - 1)
	}
	var dnames []uint64
	dnameIdx := func(s string) uint64 {
		si := strIdx(s)
		dnames = append(dnames, si)
		return uint64(len(dnames) - 1)
	}

	modDN := dnameIdx(mod)
	tplDN := dnameIdx(tpl)

	// Build DefDataType record (LF 2.x: f2=name_interned_dname, f5=record)
	var rec []byte
	for _, f := range fields {
		var bi []byte
		bi = protowire.AppendTag(bi, 1, protowire.VarintType)
		bi = protowire.AppendVarint(bi, f.builtin)
		var typ []byte
		typ = protowire.AppendTag(typ, 3, protowire.BytesType)
		typ = protowire.AppendBytes(typ, bi)
		var fwt []byte
		fwt = protowire.AppendTag(fwt, 3, protowire.VarintType)
		fwt = protowire.AppendVarint(fwt, strIdx(f.name))
		fwt = protowire.AppendTag(fwt, 2, protowire.BytesType)
		fwt = protowire.AppendBytes(fwt, typ)
		rec = protowire.AppendTag(rec, 1, protowire.BytesType)
		rec = protowire.AppendBytes(rec, fwt)
	}
	var ddt []byte
	ddt = protowire.AppendTag(ddt, 2, protowire.VarintType)
	ddt = protowire.AppendVarint(ddt, tplDN)
	ddt = protowire.AppendTag(ddt, 5, protowire.BytesType)
	ddt = protowire.AppendBytes(ddt, rec)

	// Build DefTemplate (LF 2.x: f1=tycon_interned_dname, f6=choices with f2=name_interned_str)
	var tplMsg []byte
	tplMsg = protowire.AppendTag(tplMsg, 1, protowire.VarintType)
	tplMsg = protowire.AppendVarint(tplMsg, tplDN)
	for _, ch := range choices {
		var cm []byte
		cm = protowire.AppendTag(cm, 2, protowire.VarintType)
		cm = protowire.AppendVarint(cm, strIdx(ch))
		tplMsg = protowire.AppendTag(tplMsg, 6, protowire.BytesType)
		tplMsg = protowire.AppendBytes(tplMsg, cm)
	}

	// Build Module (LF 2.x: f1=name_interned_dname, f4=data_types, f6=templates, f8=interfaces)
	var modMsg []byte
	modMsg = protowire.AppendTag(modMsg, 1, protowire.VarintType)
	modMsg = protowire.AppendVarint(modMsg, modDN)
	modMsg = protowire.AppendTag(modMsg, 4, protowire.BytesType)
	modMsg = protowire.AppendBytes(modMsg, ddt)
	modMsg = protowire.AppendTag(modMsg, 6, protowire.BytesType)
	modMsg = protowire.AppendBytes(modMsg, tplMsg)
	if iface != "" {
		ifDN := dnameIdx(iface)
		var ifMsg []byte
		ifMsg = protowire.AppendTag(ifMsg, 2, protowire.VarintType)
		ifMsg = protowire.AppendVarint(ifMsg, ifDN)
		modMsg = protowire.AppendTag(modMsg, 8, protowire.BytesType)
		modMsg = protowire.AppendBytes(modMsg, ifMsg)
	}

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
	for _, si := range dnames {
		var dn []byte
		dn = protowire.AppendTag(dn, 1, protowire.VarintType)
		dn = protowire.AppendVarint(dn, si)
		pkgMsg = protowire.AppendTag(pkgMsg, 3, protowire.BytesType)
		pkgMsg = protowire.AppendBytes(pkgMsg, dn)
	}
	pkgMsg = protowire.AppendTag(pkgMsg, 4, protowire.BytesType)
	pkgMsg = protowire.AppendBytes(pkgMsg, meta)

	// ArchivePayload: f3=minor, f4=daml_lf_2
	var payload []byte
	payload = protowire.AppendTag(payload, 3, protowire.BytesType)
	payload = protowire.AppendString(payload, "3")
	payload = protowire.AppendTag(payload, 4, protowire.BytesType)
	payload = protowire.AppendBytes(payload, pkgMsg)

	var arch []byte
	arch = protowire.AppendTag(arch, 3, protowire.BytesType)
	arch = protowire.AppendBytes(arch, payload)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	mf, _ := zw.Create("META-INF/MANIFEST.MF")
	_, _ = mf.Write([]byte("Manifest-Version: 1.0\nName: " + pkg + "-" + ver + "\nMain-Dalf: main.dalf\n"))
	df, _ := zw.Create("main.dalf")
	_, _ = df.Write(arch)
	_ = zw.Close()
	return buf.Bytes()
}

func TestInspectAndRenderRoundTripLF2(t *testing.T) {
	dar := makeSynthLF2DAR(t, "demo", "0.1.0", "Iou", "Iou",
		[]synthField{
			{name: "issuer", builtin: 6}, // PARTY
			{name: "owner", builtin: 6},  // PARTY
			{name: "label", builtin: 7},  // TEXT
			{name: "amount", builtin: 2}, // INT64
		},
		[]string{"Archive", "Transfer"},
		"",
	)
	sum, err := InspectDARBytes(dar, "demo-0.1.0.dar")
	if err != nil {
		t.Fatalf("InspectDARBytes: %v", err)
	}
	if sum.PackageName != "demo" || len(sum.Templates) != 1 {
		t.Fatalf("unexpected summary: %+v", sum)
	}
	tpl := sum.Templates[0]
	if tpl.QualifiedName() != "Iou:Iou" || len(tpl.Fields) != 4 || len(tpl.Choices) != 1 || tpl.Choices[0] != "Transfer" {
		t.Fatalf("unexpected template: %+v", tpl)
	}

	proj := t.TempDir()
	dist := filepath.Join(proj, ".daml", "dist")
	if err := os.MkdirAll(dist, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "demo-0.1.0.dar"), dar, 0o600); err != nil {
		t.Fatal(err)
	}
	yamlBytes, err := RenderScenario(sum, ".daml/dist/demo-0.1.0.dar", Options{})
	if err != nil {
		t.Fatalf("RenderScenario: %v", err)
	}
	if !strings.Contains(string(yamlBytes), `template: "#demo:Iou:Iou"`) {
		t.Fatalf("expected #pkg:Mod:Tpl in create.template, got:\n%s", yamlBytes)
	}
	outPath := filepath.Join(proj, "demo.scenario.yaml")
	if err := WriteScenario(outPath, yamlBytes); err != nil {
		t.Fatalf("WriteScenario: %v", err)
	}
	// Must refuse overwrite
	if err := WriteScenario(outPath, yamlBytes); !errors.Is(err, ErrExists) {
		t.Fatalf("second WriteScenario err = %v, want ErrExists", err)
	}
	// Round-trip through scenario.LoadFile + Validate
	doc, err := scenario.LoadFile(proj, "demo.scenario.yaml", scenario.YAMLLoader{})
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if err := scenario.Validate(*doc, proj); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestRenderSkipsComplexTemplatesAndRefusesWhenNoneRemain(t *testing.T) {
	// A DAR whose only template has a ContractId field cannot be
	// scaffolded: cdx init must refuse instead of writing TODO values.
	only := makeSynthLF2DAR(t, "vault", "0.1.0", "Vault", "Position",
		[]synthField{
			{name: "owner", builtin: 6},
			{name: "refCid", builtin: 8}, // CONTRACT_ID -> KindOther
		},
		[]string{"Close"},
		"IVault",
	)
	sum, err := InspectDARBytes(only, "vault-0.1.0.dar")
	if err != nil {
		t.Fatalf("InspectDARBytes: %v", err)
	}
	if _, err := RenderScenarioDetailed(sum, ".daml/dist/vault-0.1.0.dar", Options{}); !errors.Is(err, ErrNoScaffoldableTemplate) {
		t.Fatalf("RenderScenarioDetailed err = %v, want ErrNoScaffoldableTemplate", err)
	}
}

func TestInspectDARBytesRejectsMalformedAndTraversal(t *testing.T) {
	if _, err := InspectDARBytes(nil, "empty.dar"); !errors.Is(err, ErrInvalidDAR) {
		t.Fatalf("nil err = %v, want ErrInvalidDAR", err)
	}
	if _, err := InspectDARBytes([]byte("not a zip"), "bad.dar"); !errors.Is(err, ErrInvalidDAR) {
		t.Fatalf("bad zip err = %v, want ErrInvalidDAR", err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, _ := zw.Create("../escape.dalf")
	_, _ = f.Write([]byte("x"))
	_ = zw.Close()
	if _, err := InspectDARBytes(buf.Bytes(), "trav.dar"); !errors.Is(err, ErrInvalidDAR) {
		t.Fatalf("traversal err = %v, want ErrInvalidDAR", err)
	}
}

func FuzzInspectDARBytes(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte("not a zip"))
	f.Add([]byte("PK\x03\x04\x00\x00"))
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = InspectDARBytes(data, "fuzz.dar")
	})
}

// TestRealCompiledDARs decodes DARs produced by damlc (Daml-LF 2.3), not
// synthetic fixtures. Synthetic fixtures once encoded the wrong LF 2.x
// field numbers, so only a real compiled archive catches that class of bug.
func TestRealCompiledDARs(t *testing.T) {
	c01, err := InspectDAR("testdata/c01-create-observers-0.0.1.dar")
	if err != nil {
		t.Fatalf("c01: %v", err)
	}
	if c01.PackageName != "c01-create-observers" || len(c01.Templates) != 1 {
		t.Fatalf("c01 summary: pkg=%q templates=%d", c01.PackageName, len(c01.Templates))
	}
	got := map[string]FieldKind{}
	for _, f := range c01.Templates[0].Fields {
		got[f.Name] = f.Kind
	}
	want := map[string]FieldKind{"owner": KindParty, "reader": KindParty, "label": KindText}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("c01 field %s = %s, want %s", k, got[k], v)
		}
	}
	out, err := RenderScenario(c01, ".daml/dist/c01-create-observers-0.0.1.dar", Options{})
	if err != nil {
		t.Fatalf("c01 render: %v", err)
	}
	if !strings.Contains(string(out), "template: \"#c01-create-observers:C01:ObservedNote\"") {
		t.Errorf("c01 scenario missing package-qualified template:\n%s", out)
	}

	sh, err := InspectDAR("testdata/shapes-0.1.0.dar")
	if err != nil {
		t.Fatalf("shapes: %v", err)
	}
	kinds := map[string]FieldKind{}
	for _, tp := range sh.Templates {
		for _, f := range tp.Fields {
			kinds[tp.Name+"."+f.Name] = f.Kind
		}
	}
	for k, v := range map[string]FieldKind{
		"Invoice.amount":    KindNumeric,
		"Invoice.due":       KindDate,
		"Invoice.issuedAt":  KindTimestamp,
		"Invoice.side":      KindOther,
		"Invoice.terms":     KindOther,
		"Invoice.memo":      KindOptional,
		"Invoice.tags":      KindList,
		"Invoice.approvers": KindList,
		"Ticket.ref":        KindOther,
		"Coin.qty":          KindNumeric,
	} {
		if kinds[k] != v {
			t.Errorf("shapes field %s = %s, want %s", k, kinds[k], v)
		}
	}
	if len(sh.Interfaces) != 1 || sh.Interfaces[0] != "Shapes:Asset" {
		t.Errorf("shapes interfaces = %v, want [Shapes:Asset]", sh.Interfaces)
	}
	res, err := RenderScenarioDetailed(sh, ".daml/dist/shapes-0.1.0.dar", Options{})
	if err != nil {
		t.Fatalf("shapes render: %v", err)
	}
	if res.Primary.Name != "Coin" {
		t.Errorf("shapes primary = %s, want Coin (Invoice and Ticket have complex fields)", res.Primary.QualifiedName())
	}
	// Invoice (enum and record fields) and Ticket (ContractId) are now
	// scaffoldable, so nothing is skipped.
	if len(res.Skipped) != 0 || strings.Contains(string(res.YAML), "# Skipped templates") {
		t.Errorf("shapes skipped = %d, want 0", len(res.Skipped))
	}
}

func TestWriteScenarioModeMatchesCdxNew(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.scenario.yaml")
	if err := WriteScenario(path, []byte("version: 1\n")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Errorf("mode = %o, want 0644 (same as files written by cdx new)", info.Mode().Perm())
	}
}
