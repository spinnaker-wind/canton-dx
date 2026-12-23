// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpserver

// Guard G2 companion: the pinned exported API of internal/mcpfs (M4 slice
// S5a, independent security review LOW-A of the review of PR 353).
//
// Problem. Guard G2 refuses a reference to mcpfs.Open and mcpfs.SafeReader
// from every guarded package except mcpfs (the two functions that choose
// the directory the server reads from). That is a list of two names. A
// calls between two guarded packages is not recorded in calls.txt, so a
// later change INSIDE mcpfs that re-exports the capability under another
// name, for example
//
//	func OpenAt(dir string) (*Workspace, error) { return Open(dir, SafeReader) }
//	var Reader2 = SafeReader
//
// and is then called from internal/mcptools would pass G2 with no allowlist
// diff (independent security review probes P9 and P10).
//
// Fix. The exported API of internal/mcpfs is pinned in
// testdata/mcpfs-exports.txt, a guard-allowlist file. Every exported
// function, method, type (with the exported fields of a struct), variable
// and constant of the package is one line, printed from the syntax tree, so
// the line shows the signature or the value. Any change of that API,
// including a new wrapper or alias, is a diff of the file and needs
// [GUARD-ALLOWLIST] and the independent security reviewer's line-by-line review. The file is
// regenerated only by copying the "expected file body" that a failing test
// prints, after reviewing each changed line.
//
// Follow-up (M4 slice S5b, independent security review LOW-1 of the review of PRs 354 and 355).
// The first version of the listing skipped two things a caller can still
// reach, so a probe passed every guard (independent security review probe A3):
//
//	type zzInner struct{}
//	func (zzInner) ZZReopen(dir string) (*Workspace, error) { return Open(dir, SafeReader) }
//	type Workspace struct { zzInner; ... }   // embedded: ZZReopen is promoted
//
// (1) It printed only the NAMED exported fields of a struct, so an embedded
// field (which promotes that type's whole exported method and field set
// into the struct) left the line "type Workspace struct{}" unchanged.
// (2) It skipped every exported method whose receiver type is unexported,
// on the argument that such a method is unreachable from outside; an
// embedded unexported type is exactly how it becomes reachable.
//
// Now the listing contains: every embedded field of an exported struct
// (line "type Workspace struct{embedded zzInner}", pointer embedding keeps
// its star); every exported method of EVERY receiver type, unexported ones
// included (line "method (zzInner) ZZReopen(...)"); and every unexported
// struct or interface type that declares an exported field, an embedded
// field or an exported method (line "type zzInner struct{...}"), because
// that is the part of the full method and field set that can be promoted.
// An unexported type with nothing exported and nothing embedded stays
// invisible. A type from another package that is embedded (for example
// io.Reader) is covered by the "embedded" word on the struct line: its
// promoted method set is that package's API, and any embedding is a diff.
// This is syntax-only on purpose (no type-checker, no export data), so the
// test stays a few milliseconds and cannot be skewed by the toolchain.
//
// Scope. Only internal/mcpfs is pinned: it is the one guarded package that
// can choose a root directory. The sole legitimate caller of Open and
// SafeReader is cmd/cdx/mcpcmd.go, which guard G4 (slice S5c) must pin as
// the only opener; G4 does not exist yet, so the refusal in G2 stays the
// only rule until then. The test uses go/parser and go/printer only; it
// type-checks nothing and starts no process.

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

// mcpfsDir is the package whose API is pinned, relative to the module root.
const mcpfsDir = "internal/mcpfs"

// exportsFile is the committed golden under testdata.
const exportsFile = "mcpfs-exports.txt"

// printNode prints an AST node on one line (runs of white space collapse
// to one space).
func printNode(fset *token.FileSet, n any) string {
	var b bytes.Buffer
	if err := printer.Fprint(&b, fset, n); err != nil {
		return "<unprintable>"
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// exportedAPI returns the sorted API lines of the non-test Go files in
// files (file name to content). Exported methods of unexported receiver
// types ARE listed (they become reachable when the type is embedded in an
// exported struct; independent security review LOW-1 of PRs 354 and 355), and so are the
// embedded fields of every struct and the unexported types that carry an
// exported or embedded member. A file that does not parse is an error, so
// the guard fails closed.
func exportedAPI(files map[string]string) ([]string, error) {
	var out []string
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") || !strings.HasSuffix(name, ".go") {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, files[name], parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if !d.Name.IsExported() {
					continue
				}
				sig := printNode(fset, d.Type) // "func(params) results"
				sig = strings.TrimPrefix(sig, "func")
				if d.Recv == nil {
					out = append(out, "func "+d.Name.Name+sig)
					continue
				}
				// Every receiver type is listed, exported or not (LOW-1).
				recv := printNode(fset, d.Recv.List[0].Type)
				out = append(out, "method ("+recv+") "+d.Name.Name+sig)
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						alias := ""
						if s.Assign.IsValid() {
							alias = "= "
						}
						if st, ok := s.Type.(*ast.StructType); ok {
							var fields []string
							for _, fl := range st.Fields.List {
								if len(fl.Names) == 0 {
									// An embedded field promotes the whole
									// method and field set of its type, so
									// it is always listed, exported or not.
									fields = append(fields, "embedded "+printNode(fset, fl.Type))
									continue
								}
								for _, fn := range fl.Names {
									if fn.IsExported() {
										fields = append(fields, fn.Name+" "+printNode(fset, fl.Type))
									}
								}
							}
							// An unexported struct type is listed only when
							// it carries something that could be promoted.
							if s.Name.IsExported() || len(fields) > 0 {
								out = append(out, "type "+s.Name.Name+" struct{"+strings.Join(fields, "; ")+"}")
							}
							continue
						}
						if it, ok := s.Type.(*ast.InterfaceType); ok && !s.Name.IsExported() {
							// An unexported interface can be embedded too;
							// list it only when it has any method or
							// embedded interface (anything it could promote).
							if len(it.Methods.List) > 0 {
								out = append(out, "type "+s.Name.Name+" "+alias+printNode(fset, s.Type))
							}
							continue
						}
						if !s.Name.IsExported() {
							continue
						}
						out = append(out, "type "+s.Name.Name+" "+alias+printNode(fset, s.Type))
					case *ast.ValueSpec:
						for i, n := range s.Names {
							if !n.IsExported() {
								continue
							}
							line := d.Tok.String() + " " + n.Name
							if s.Type != nil {
								line += " " + printNode(fset, s.Type)
							}
							if len(s.Values) == len(s.Names) {
								line += " = " + printNode(fset, s.Values[i])
							} else if len(s.Values) > 0 {
								line += " = " + printNode(fset, s.Values[0])
							}
							out = append(out, line)
						}
					}
				}
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

// readPackageFiles reads every .go file directly in dir.
func readPackageFiles(dir string) (map[string]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	files := map[string]string{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		files[e.Name()] = string(b)
	}
	return files, nil
}

// TestMcpfsExportsPinned compares the exported API of internal/mcpfs with
// testdata/mcpfs-exports.txt.
func TestMcpfsExportsPinned(t *testing.T) {
	root := moduleRoot(t)
	files, err := readPackageFiles(filepath.Join(root, mcpfsDir))
	if err != nil {
		t.Fatal(err)
	}
	got, err := exportedAPI(files)
	if err != nil {
		t.Fatal(err)
	}
	if d := diffLines(readLines(t, exportsFile), got); len(d) > 0 {
		t.Errorf("testdata/%s differs from the exported API of %s (review each line; a new exported name can re-open the root-choosing capability, independent security review LOW-A):\n%s\n\nexpected file body:\n%s",
			exportsFile, mcpfsDir, strings.Join(d, "\n"), strings.Join(got, "\n"))
	}
	// The two root choosers G2 refuses by name must still be there: if one
	// is renamed, this fails before the refusal list goes stale unnoticed.
	for _, want := range []string{"func Open(", "var SafeReader Reader"} {
		if !slices.ContainsFunc(got, func(l string) bool { return strings.HasPrefix(l, want) }) {
			t.Errorf("the exported API has no line starting %q: G2's rootChoosers list is stale", want)
		}
	}
}

// TestMcpfsExportsTwins plants the probes of the independent security reviewer's reviews (a wrapper
// and a variable alias of the root choosers, and, since slice S5b, the
// embedded-type probe A3) and further shapes of new exported API into a
// copy of the package, and requires the API listing to differ from the
// pinned one for each.
func TestMcpfsExportsTwins(t *testing.T) {
	root := moduleRoot(t)
	files, err := readPackageFiles(filepath.Join(root, mcpfsDir))
	if err != nil {
		t.Fatal(err)
	}
	pinned := readLines(t, exportsFile)
	base, err := exportedAPI(files)
	if err != nil || len(diffLines(pinned, base)) != 0 {
		t.Fatalf("baseline does not match the pinned file: %v", err)
	}
	twins := map[string]string{
		"P9 exported wrapper":    "package mcpfs\n\nfunc ZZOpenAt(dir string) (*Workspace, error) { return Open(dir, SafeReader) }\n",
		"P10 exported var alias": "package mcpfs\n\nvar ZZReader = SafeReader\n",
		"exported method":        "package mcpfs\n\nfunc (w *Workspace) ZZRoot() string { return w.dir }\n",
		"exported constant":      "package mcpfs\n\nconst ZZLimit = 1\n",
		"exported type alias":    "package mcpfs\n\ntype ZZReaderType = Reader\n",
		"exported struct field":  "package mcpfs\n\ntype ZZBox struct{ Read Reader }\n",
	}
	for name, src := range twins {
		t.Run(name, func(t *testing.T) {
			planted := map[string]string{"zz_twin.go": src}
			for k, v := range files {
				planted[k] = v
			}
			got, err := exportedAPI(planted)
			if err != nil {
				t.Fatal(err)
			}
			if len(diffLines(pinned, got)) == 0 {
				t.Errorf("planted %q does not change the exported API listing", name)
			}
		})
	}
	// The probes of the independent security reviewer's review of PRs 354 and 355 (LOW-1): each one
	// changes the struct definition of Workspace itself (embedding a type),
	// so the twin edits mcpfs.go in memory and adds one planted file. Every
	// edit asserts that it really applied, so a refactor of mcpfs.go cannot
	// turn a twin into a vacuous pass.
	const wsHead = "type Workspace struct {"
	embedTwins := map[string]struct{ embed, planted string }{
		"A3 embedded unexported type with an exported method (independent security review probe)": {
			"zzInner", "package mcpfs\n\ntype zzInner struct{}\n\nfunc (zzInner) ZZReopen(dir string) (*Workspace, error) { return Open(dir, SafeReader) }\n"},
		"A3 variant: pointer embedding": {
			"*zzInner", "package mcpfs\n\ntype zzInner struct{}\n\nfunc (*zzInner) ZZReopen(dir string) (*Workspace, error) { return Open(dir, SafeReader) }\n"},
		"embedded unexported struct with an exported field": {
			"zzBox", "package mcpfs\n\ntype zzBox struct{ ZZRead Reader }\n"},
		"embedded unexported interface": {
			"zzOpener", "package mcpfs\n\ntype zzOpener interface{ ZZReopen(dir string) (*Workspace, error) }\n"},
		"embedded standard-library type": {
			"io.Reader", "package mcpfs\n"},
	}
	for name, tw := range embedTwins {
		t.Run(name, func(t *testing.T) {
			main, ok := files["mcpfs.go"]
			if !ok || !strings.Contains(main, wsHead) {
				t.Fatalf("mcpfs.go no longer contains %q: update this twin", wsHead)
			}
			planted := map[string]string{"zz_twin.go": tw.planted}
			for k, v := range files {
				planted[k] = v
			}
			planted["mcpfs.go"] = strings.Replace(main, wsHead, wsHead+"\n\t"+tw.embed, 1)
			got, err := exportedAPI(planted)
			if err != nil {
				t.Fatal(err)
			}
			if len(diffLines(pinned, got)) == 0 {
				t.Errorf("planted %q does not change the exported API listing", name)
			}
		})
	}
	t.Run("an exported method on an unexported type is listed even when nothing embeds it", func(t *testing.T) {
		planted := map[string]string{"zz_twin.go": "package mcpfs\n\ntype zzInner struct{}\n\nfunc (zzInner) ZZReopen(dir string) (*Workspace, error) { return Open(dir, SafeReader) }\n"}
		for k, v := range files {
			planted[k] = v
		}
		got, err := exportedAPI(planted)
		if err != nil {
			t.Fatal(err)
		}
		want := "method (zzInner) ZZReopen(dir string) (*Workspace, error)"
		if !slices.Contains(got, want) {
			t.Errorf("the listing lacks %q:\n%s", want, strings.Join(got, "\n"))
		}
	})
	t.Run("the struct line names an embedded field", func(t *testing.T) {
		planted := map[string]string{"zz_twin.go": "package mcpfs\n\ntype ZZBox struct {\n\tio.Reader\n\t*zzInner\n\tNamed Reader\n\thidden int\n}\n"}
		got, err := exportedAPI(planted)
		if err != nil {
			t.Fatal(err)
		}
		want := "type ZZBox struct{embedded io.Reader; embedded *zzInner; Named Reader}"
		if !slices.Contains(got, want) {
			t.Errorf("the listing lacks %q:\n%s", want, strings.Join(got, "\n"))
		}
	})
	t.Run("an unexported type with nothing exported and nothing embedded is not API", func(t *testing.T) {
		planted := map[string]string{"zz_twin.go": "package mcpfs\n\ntype zzPlain struct{ n int }\n\nfunc (zzPlain) zzHidden() {}\n\ntype zzEmptyIface interface{}\n"}
		for k, v := range files {
			planted[k] = v
		}
		got, err := exportedAPI(planted)
		if err != nil || len(diffLines(pinned, got)) != 0 {
			t.Errorf("an unexported, empty type changed the listing: %v %v", err, diffLines(pinned, got))
		}
	})
	t.Run("unexported additions and test files are not API", func(t *testing.T) {
		planted := map[string]string{
			"zz_twin.go":      "package mcpfs\n\nfunc zzOpen(dir string) (*Workspace, error) { return Open(dir, SafeReader) }\n",
			"zz_twin_test.go": "package mcpfs\n\nfunc ZZTest() {}\n",
		}
		for k, v := range files {
			planted[k] = v
		}
		got, err := exportedAPI(planted)
		if err != nil || len(diffLines(pinned, got)) != 0 {
			t.Errorf("unexported code or a test file changed the listing: %v", err)
		}
	})
	t.Run("an unparsable file fails closed", func(t *testing.T) {
		if _, err := exportedAPI(map[string]string{"zz.go": "package"}); err == nil {
			t.Error("no error for an unparsable file")
		}
	})
	_ = fmt.Sprint
}
