// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package darinit

// Synthetic Daml-LF 2.x archive builder used only by tests. It writes the
// protobuf wire format directly (field numbers from daml_lf2.proto) so the
// structured-field tests can describe records, variants, enums, ContractId
// fields, generic data types, and deliberately malformed archives without a
// Daml SDK. Real compiler output is covered separately by the checked-in
// shapes-0.1.0.dar fixture.

import (
	"archive/zip"
	"bytes"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
)

// lfType is one Daml-LF type expression in a synthetic archive.
type lfType struct {
	builtin int      // >= 0: builtin type code (LF 2.x BuiltinType); -1: not a builtin
	args    []lfType // builtin type arguments, or type constructor arguments
	con     string   // non-empty: a type constructor "Module:Name" in this package
	foreign bool     // the type constructor lives in an imported package
	param   string   // non-empty: a type variable
	intern  int      // >= 0: an interned type index; -1: not interned
	raw     []byte   // non-nil: raw bytes used verbatim as the encoded Type
}

// builtin constructors for synthetic types.
func tB(code int, args ...lfType) lfType { return lfType{builtin: code, args: args, intern: -1} }
func tParty() lfType                     { return tB(6) }
func tText() lfType                      { return tB(7) }
func tInt() lfType                       { return tB(2) }
func tList(e lfType) lfType              { return tB(10, e) }
func tOpt(e lfType) lfType               { return tB(9, e) }
func tCid(e lfType) lfType               { return tB(8, e) }
func tCon(mod, name string, args ...lfType) lfType {
	return lfType{builtin: -1, con: mod + ":" + name, args: args, intern: -1}
}
func tIntern(i int) lfType { return lfType{builtin: -1, intern: i} }

// lfData is one synthetic data type definition.
type lfData struct {
	module string
	name   string   // dotted name, e.g. "Terms" or "Shape.Circle"
	params []string // type parameter names
	form   string   // "record", "variant", "enum", or "none"
	fields []lfField
	ctors  []string // enum constructors
}

type lfField struct {
	name string
	typ  lfType
}

// lfTemplate is one synthetic template. Its payload record is the data type
// in the same module with the same name.
type lfTemplate struct {
	module string
	name   string
}

// lfPkg is a whole synthetic package.
type lfPkg struct {
	name     string
	version  string
	datas    []lfData
	tpls     []lfTemplate
	interned []lfType // interned_types table
	lf1      bool     // encode as Daml-LF 1.x instead of 2.x
}

type lfEnc struct {
	strs   []string
	dnames [][]uint64
}

func (e *lfEnc) str(s string) uint64 {
	for i, x := range e.strs {
		if x == s {
			return uint64(i)
		}
	}
	e.strs = append(e.strs, s)
	return uint64(len(e.strs) - 1)
}

func (e *lfEnc) dname(s string) uint64 {
	var segs []uint64
	for _, p := range splitDots(s) {
		segs = append(segs, e.str(p))
	}
	e.dnames = append(e.dnames, segs)
	return uint64(len(e.dnames) - 1)
}

func splitDots(s string) []string {
	var out []string
	cur := ""
	for _, r := range s {
		if r == '.' {
			out = append(out, cur)
			cur = ""
			continue
		}
		cur += string(r)
	}
	return append(out, cur)
}

func pbBytes(b []byte, num protowire.Number, v []byte) []byte {
	b = protowire.AppendTag(b, num, protowire.BytesType)
	return protowire.AppendBytes(b, v)
}

func pbVarint(b []byte, num protowire.Number, v uint64) []byte {
	b = protowire.AppendTag(b, num, protowire.VarintType)
	return protowire.AppendVarint(b, v)
}

func (e *lfEnc) typ(t lfType, lf1 bool) []byte {
	if t.raw != nil {
		return t.raw
	}
	var b []byte
	switch {
	case t.intern >= 0:
		num := protowire.Number(8)
		if lf1 {
			num = 13
		}
		return pbVarint(b, num, uint64(t.intern))
	case t.builtin >= 0:
		var bi []byte
		bi = pbVarint(bi, 1, uint64(t.builtin))
		for _, a := range t.args {
			bi = pbBytes(bi, 2, e.typ(a, lf1))
		}
		return pbBytes(b, 3, bi)
	case t.con != "":
		mod, name := t.con, ""
		for i := 0; i < len(t.con); i++ {
			if t.con[i] == ':' {
				mod, name = t.con[:i], t.con[i+1:]
			}
		}
		var mid []byte
		if t.foreign {
			mid = pbVarint(mid, 3, e.str("0123456789abcdef"))
		} else {
			mid = pbBytes(mid, 1, nil) // self_package_id
		}
		mid = pbVarint(mid, 2, e.dname(mod))
		var cid []byte
		cid = pbBytes(cid, 1, mid)
		if lf1 {
			cid = pbVarint(cid, 3, e.dname(name))
		} else {
			cid = pbVarint(cid, 2, e.dname(name))
		}
		var con []byte
		con = pbBytes(con, 1, cid)
		for _, a := range t.args {
			con = pbBytes(con, 2, e.typ(a, lf1))
		}
		return pbBytes(b, 2, con)
	case t.param != "":
		var v []byte
		v = pbVarint(v, 3, e.str(t.param))
		return pbBytes(b, 1, v)
	}
	return b
}

func (e *lfEnc) fwt(f lfField, lf1 bool) []byte {
	var b []byte
	b = pbVarint(b, 3, e.str(f.name))
	b = pbBytes(b, 2, e.typ(f.typ, lf1))
	return b
}

func (e *lfEnc) data(d lfData, lf1 bool) []byte {
	var b []byte
	if lf1 {
		b = pbVarint(b, 8, e.dname(d.name))
	} else {
		b = pbVarint(b, 2, e.dname(d.name))
	}
	for _, p := range d.params {
		var tv []byte
		tv = pbVarint(tv, 1, e.str(p))
		pn := protowire.Number(3)
		if lf1 {
			pn = 2
		}
		b = pbBytes(b, pn, tv)
	}
	var fields []byte
	for _, f := range d.fields {
		fields = pbBytes(fields, 1, e.fwt(f, lf1))
	}
	switch d.form {
	case "record":
		n := protowire.Number(5)
		if lf1 {
			n = 3
		}
		b = pbBytes(b, n, fields)
	case "variant":
		n := protowire.Number(6)
		if lf1 {
			n = 4
		}
		b = pbBytes(b, n, fields)
	case "enum":
		var en []byte
		for _, c := range d.ctors {
			en = pbVarint(en, 2, e.str(c))
		}
		b = pbBytes(b, 7, en)
	}
	return b
}

// buildLF encodes the package and wraps it in a DAR zip.
func (p lfPkg) build(t *testing.T) []byte {
	t.Helper()
	e := &lfEnc{}
	// Reserve metadata strings first so indexes are stable.
	e.str(p.name)
	e.str(p.version)
	mods := []string{}
	seen := map[string]bool{}
	for _, d := range p.datas {
		if !seen[d.module] {
			seen[d.module] = true
			mods = append(mods, d.module)
		}
	}
	for _, tp := range p.tpls {
		if !seen[tp.module] {
			seen[tp.module] = true
			mods = append(mods, tp.module)
		}
	}
	var modMsgs [][]byte
	for _, m := range mods {
		var mm []byte
		if p.lf1 {
			mm = pbVarint(mm, 8, e.dname(m))
		} else {
			mm = pbVarint(mm, 1, e.dname(m))
		}
		for _, d := range p.datas {
			if d.module != m {
				continue
			}
			n := protowire.Number(4)
			if p.lf1 {
				n = 5
			}
			mm = pbBytes(mm, n, e.data(d, p.lf1))
		}
		for _, tp := range p.tpls {
			if tp.module != m {
				continue
			}
			var tm []byte
			if p.lf1 {
				tm = pbVarint(tm, 8, e.dname(tp.name))
			} else {
				tm = pbVarint(tm, 1, e.dname(tp.name))
			}
			n := protowire.Number(6)
			if p.lf1 {
				n = 7
			}
			mm = pbBytes(mm, n, tm)
		}
		modMsgs = append(modMsgs, mm)
	}
	var interned [][]byte
	for _, it := range p.interned {
		interned = append(interned, e.typ(it, p.lf1))
	}
	var meta []byte
	meta = pbVarint(meta, 1, 0)
	meta = pbVarint(meta, 2, 1)
	var pkg []byte
	for _, mm := range modMsgs {
		pkg = pbBytes(pkg, 1, mm)
	}
	for _, s := range e.strs {
		pkg = pbBytes(pkg, 2, []byte(s))
	}
	for _, dn := range e.dnames {
		var d []byte
		for _, s := range dn {
			d = pbVarint(d, 1, s)
		}
		pkg = pbBytes(pkg, 3, d)
	}
	pkg = pbBytes(pkg, 4, meta)
	for _, it := range interned {
		pkg = pbBytes(pkg, 5, it)
	}
	var payload []byte
	payload = pbBytes(payload, 3, []byte("3"))
	if p.lf1 {
		payload = pbBytes(payload, 2, pkg)
	} else {
		payload = pbBytes(payload, 4, pkg)
	}
	arch := pbBytes(nil, 3, payload)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	mf, _ := zw.Create("META-INF/MANIFEST.MF")
	_, _ = mf.Write([]byte("Manifest-Version: 1.0\nName: " + p.name + "-" + p.version + "\nMain-Dalf: main.dalf\n"))
	df, _ := zw.Create("main.dalf")
	_, _ = df.Write(arch)
	_ = zw.Close()
	return buf.Bytes()
}
