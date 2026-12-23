// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpserver

// Guard G2, the function allowlist of design note section 13. It
// type-checks every non-test file of the guarded packages with go/types
// (imports resolved from the export data "go list -export" reports) and
// records every function or method outside the guarded packages that the
// code calls or merely references (a function value such as f := os.Remove
// counts), plus package-level function variables of other packages. Dot
// and renamed imports resolve through the type information, so the name in
// the source does not matter. Then:
//
//   - the recorded set must equal testdata/calls.txt exactly ("call <name>"
//     lines, names as types.Func.FullName prints them);
//   - no recorded name may be on the deny list (writers, process and
//     network calls, syscall, golang.org/x/sys, reflective calls), and a
//     second name layer refuses writer-like names of the os, os/exec,
//     syscall, io/ioutil, safeio and scaffold packages whatever the type;
//   - every standard-library name must be on the read-only standard-library
//     allowlist below;
//   - the guarded files must not import os/exec, syscall, unsafe, C,
//     plugin, io/ioutil, net, net/http or golang.org/x/sys/....
//
// Interface-method calls resolve to the interface method (for example
// "(io.Reader).Read"); the guard is a detector there, and the kernel
// write-class filter of slice S10 carries the guarantee.
//
// Hardening after the independent security review of PR #346 (MEDIUM-1 and LOW-1/2,
// report review-346-e0f8474f-2026-12-15, slice M4-S3 commit 1):
//
//   - a method of an interface declared inside a guarded package (a named
//     local interface, an anonymous interface in a type assertion, or a
//     type-parameter constraint) is recorded as "(local-iface).<Name>"
//     instead of being skipped, so a call such as x.Write on os.Stdout
//     through a local interface is visible; writer-like method names
//     (ifaceWriterNames) are refused on any interface receiver, and WriteTo
//     and ReadFrom are refused on every receiver;
//   - package-level variables of other packages that are not functions are
//     recorded as "var <pkg>.<Name>" lines; os.Stdin, os.Stdout, os.Stderr
//     and os.Args are refused by name;
//   - reflect and io/fs are no longer allowed wholesale: only the listed
//     names are, and the dynamic-call and unsafe-memory names of reflect
//     (Method, Interface, NewAt, UnsafePointer, UnsafeAddr, MakeFunc,
//     Set*) and the listing names of io/fs and *os.File are refused (ADR
//     0010: the server never lists directories, globs or searches);
//   - writer-taking constructors (encoding/json.NewEncoder, encoding/hex
//     NewEncoder and Dumper) are refused;
//   - the builtins print and println (they write to stderr) are recorded as
//     "builtin.print" and "builtin.println" and refused;
//   - os.Stat and os.SameFile are allowed only in package
//     internal/mcpfs; os.OpenRoot, os.OpenInRoot and every method of
//     *os.Root are refused everywhere (M4-S4 commit 1: the S3 allowance
//     for os.OpenRoot had no caller, so it was dropped; it comes back with
//     twins when a caller exists);
//
// Hardening in slice M4-S4 (independent security review of PR #348, MEDIUM-1, LOW-3,
// LOW-4):
//
//   - calls.txt is no longer one global union. Every line names the guarded
//     package that uses the callee ("call mcptools (*regexp.Regexp).MatchString",
//     "var mcpfs os.ErrNotExist"), and the test compares the per-package
//     sets, so a call added in package B shows as a diff for B even when
//     package A already uses it. Before this, a filesystem-reaching
//     function allowed for mcpfs was silently allowed for every guarded
//     package;
//   - any function of internal/safeio is refused outside internal/mcpfs
//     (only mcpfs may open workspace files); reflect's FieldByName and Uint
//     and os.Lstat left the allowlist in commit 3, when the hard-link check
//     moved into safeio;
//   - scenario.Validate, scenario.LoadFile and scenario.ReadDARs (they take
//     a workspace root and open files under it) are refused in every
//     guarded package; the MCP packages call the root-less
//     scenario.ValidateStatic instead (commit 2);
//   - the interface-method deny list gains Chdir and the other
//     process-state and write-class names.
//
// Hardening in the M4-S4 follow-up (independent security review of PRs #351 and #352,
// MEDIUM-2):
//
//   - a call from one guarded package into another is not recorded in
//     calls.txt and, before this change, was not checked either. So a
//     capability that internal/mcpfs re-exports (mcpfs.SafeReader, a
//     variable holding safeio.ReadFileNoHardLink, and mcpfs.Open, which
//     takes any directory) stayed reachable from internal/mcptools even
//     though internal/safeio itself is refused there: a probe that called
//     mcpfs.SafeReader("/etc", "hostname", 4096) read a host file with G2
//     green and an empty calls.txt diff. rootChoosers lists the two names;
//     rootChooserReason refuses any reference to them (call, function
//     value, variable use, any import style) from every guarded package
//     except internal/mcpfs, which defines them. The host (cmd/cdx/mcpcmd.go,
//     outside G2, pinned by guard G4 in slice S5c) is the one place that
//     opens the workspace and hands the tools a *mcpfs.Workspace. Test
//     files are not scanned, so tests may still build a Workspace over a
//     temporary directory.

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// bannedImports may not be imported by a guarded non-test file.
var bannedImports = []string{"os/exec", "syscall", "unsafe", "C", "plugin", "io/ioutil", "net", "net/http"}

// deniedPackages: any function of these packages is refused.
var deniedPackages = []string{"os/exec", "syscall", "plugin", "io/ioutil", "net", "net/http", "unsafe"}

// deniedNames are refused by exact name (types.Func.FullName form).
// Repository writers are added with the module path in deniedFor.
var deniedNames = []string{
	"os.Create", "os.OpenFile", "os.WriteFile", "os.Truncate", "os.Link", "os.Symlink",
	"os.Chtimes", "os.Chown", "os.Lchown", "os.Chmod", "os.Mkdir", "os.MkdirAll",
	"os.Remove", "os.RemoveAll", "os.Rename", "os.CreateTemp", "os.MkdirTemp",
	"os.StartProcess", "os.NewFile", "os.Pipe", "os.Exit", "os.Chdir", "os.Setenv", "os.Unsetenv",
	"os.Clearenv", "os.CopyFS", "os.OpenInRoot", "os.DirFS", "os.ReadDir",
	"(*os.File).Write", "(*os.File).WriteString", "(*os.File).WriteAt", "(*os.File).Truncate",
	"(*os.File).Chmod", "(*os.File).Chown", "(*os.File).Sync", "(*os.File).ReadFrom",
	"(*os.File).Fd", "(*os.File).SyscallConn",
	"(*os.File).ReadDir", "(*os.File).Readdir", "(*os.File).Readdirnames", "(*os.File).WriteTo",
	// The whole os.Root family (M4-S4 commit 1, #348 LOW-3): no caller
	// exists, safeio opens its own root.
	"os.OpenRoot",
	// The protocol channel and the process arguments (MEDIUM-1 item 2).
	"var os.Stdin", "var os.Stdout", "var os.Stderr", "var os.Args",
	// Reflective dynamic calls and unsafe memory (MEDIUM-1 item 4).
	"(reflect.Value).Call", "(reflect.Value).CallSlice", "(reflect.Value).MethodByName",
	"(reflect.Type).MethodByName", "(reflect.Value).Method", "(reflect.Type).Method",
	"(reflect.Value).Interface", "reflect.NewAt", "(reflect.Value).UnsafePointer",
	"(reflect.Value).UnsafeAddr", "(reflect.Value).Pointer", "reflect.MakeFunc",
	// Writer-taking constructors of allowed packages (MEDIUM-1 item 3).
	"encoding/json.NewEncoder", "encoding/hex.NewEncoder", "encoding/hex.Dumper",
	// Directory listing and globbing (LOW-1; ADR 0010).
	"io/fs.ReadDir", "io/fs.WalkDir", "io/fs.Glob", "io/fs.Sub",
	"(io/fs.ReadDirFS).ReadDir", "(io/fs.ReadDirFile).ReadDir", "(io/fs.GlobFS).Glob", "(io/fs.SubFS).Sub",
	"(*os.Root).FS",
	// The stderr-writing builtins (MEDIUM-1 item 5, LOW-3).
	"builtin.print", "builtin.println",
}

// deniedPrefixes are refused for every name that starts with them: the
// setters of reflect.Value (Set, SetInt, SetMapIndex, ...).
var deniedPrefixes = []string{"(reflect.Value).Set"}

// ifaceWriterNames are refused for a method of any interface, wherever the
// interface is declared (MEDIUM-1 item 1): through an interface the static
// type of the receiver is unknown, so the name is the only signal.
var ifaceWriterNames = []string{
	"Write", "WriteString", "WriteAt", "WriteTo", "ReadFrom", "WriteByte", "WriteRune",
	"Truncate", "Chmod", "Chown", "Sync", "Fd", "SyscallConn", "Seek", "ReadDir", "Readdir",
	"Readdirnames", "Glob", "Sub",
	// Process state and write-class names added in M4-S4 (#348 LOW-4).
	"Chdir", "Chtimes", "Lchown", "Mkdir", "MkdirAll", "Remove", "RemoveAll", "Rename", "Create",
	"Link", "Symlink", "Exec", "Start", "Run", "Setenv", "Unsetenv", "Clearenv", "Exit", "Kill", "Signal",
}

// anyReceiverDenied are method names refused on every receiver, concrete
// or interface: they move bytes to or from an arbitrary io.Writer or
// io.Reader ((*bytes.Buffer).WriteTo, (*strings.Reader).WriteTo, ...).
var anyReceiverDenied = []string{"WriteTo", "ReadFrom"}

// rootChoosers are the names, in "<package path>.<Name>" form, of the
// internal/mcpfs functions and variables that choose which directory the
// server reads (M4-S4 follow-up, independent security review MEDIUM-2): SafeReader is the
// production reader (it takes the root as an argument) and Open pins any
// directory it is given. Only the host picks the workspace root, so every
// guarded package except internal/mcpfs itself is refused a reference to
// them. The module path is prepended in rootChooserReason.
var rootChoosers = []string{"/internal/mcpfs.Open", "/internal/mcpfs.SafeReader"}

// rootChooserReason returns why a reference to the callee name from the
// guarded package path is refused, or "". Unlike denyReason it also sees
// references from one guarded package to another, which the scan otherwise
// skips because they are not recorded in calls.txt. A package that defines
// a root chooser (internal/mcpfs) may use its own.
func rootChooserReason(module, path, name string) string {
	if path == module+"/internal/mcpfs" {
		return ""
	}
	for _, suffix := range rootChoosers {
		if name == module+suffix {
			return "chooses the workspace root; referenced only by internal/mcpfs itself and the host (cmd/cdx/mcpcmd.go, guard G4)"
		}
	}
	return ""
}

// mcpfsOnlyNames are allowed only in package internal/mcpfs, the one
// package that may touch the file system (#346 LOW-2). os.Lstat, and the
// reflect pair that read a link count, were dropped in M4-S4 commit 3: the
// hard-link check now runs inside safeio on the opened descriptor.
var mcpfsOnlyNames = []string{"os.Stat", "os.SameFile"}

// writerLikeNames is the second, name-only layer: these bare names are
// refused for any function or method of the packages in nameLayerPkgs.
var writerLikeNames = []string{
	"Create", "CreateTree", "WriteFile", "Truncate", "Link", "Symlink", "Chtimes", "Chown",
	"Chmod", "Mkdir", "MkdirAll", "Remove", "RemoveAll", "Rename", "CreateTemp", "MkdirTemp",
	"StartProcess", "Command", "CommandContext", "Exec", "ForkExec",
}

// stdAllowedPackages are standard-library packages whose functions are
// all in-memory computations (deniedNames, deniedPrefixes and
// anyReceiverDenied still apply). reflect and io/fs were removed after the
// #346 review: their names are listed one by one in stdAllowedNames.
var stdAllowedPackages = []string{
	"", "bytes", "cmp", "crypto/sha256", "embed", "encoding/hex", "encoding/json", "errors", "hash",
	"iter", "maps", "math", "math/bits", "path", "regexp", "slices", "sort",
	"strconv", "strings", "unicode", "unicode/utf8",
}

// stdAllowedNames are individually allowed standard-library functions.
var stdAllowedNames = []string{
	"fmt.Sprintf", "fmt.Sprint", "fmt.Errorf",
	"os.Stat", "os.SameFile",
	"var os.ErrNotExist", "var io/fs.ErrNotExist", "var io.EOF", "var io.ErrUnexpectedEOF",
	// reflect: field and struct-tag inspection only (the 14 names S2 uses).
	"(reflect.StructField).IsExported", "(reflect.StructTag).Get", "(reflect.StructTag).Lookup",
	"(reflect.Type).Field", "(reflect.Type).Name", "(reflect.Type).NumField",
	"(reflect.Value).Elem", "(reflect.Value).Field", "(reflect.Value).Index", "(reflect.Value).IsNil",
	"(reflect.Value).IsZero", "(reflect.Value).Kind", "(reflect.Value).Len", "(reflect.Value).Type",
	"reflect.ValueOf",
	// io/fs: file-information reads only, no listing.
	"(io/fs.FileInfo).IsDir", "(io/fs.FileInfo).Mode", "(io/fs.FileInfo).Sys", "(io/fs.FileInfo).Size",
	"(io/fs.FileInfo).Name", "(io/fs.FileMode).IsRegular", "(io/fs.FileMode).IsDir", "(io/fs.FileMode).Type",
	"(*os.File).Read", "(*os.File).Stat", "(*os.File).Close", "(*os.File).Name",
	"io.ReadAll", "io.LimitReader", "(io.Reader).Read", "(io.Closer).Close",
	// Lexical path helpers used by internal/mcpfs (slice S3). They only
	// compute strings; Glob, Walk, WalkDir and EvalSymlinks stay refused
	// (no listing, no search: design note section 8 item 5).
	"path/filepath.Join", "path/filepath.Clean", "path/filepath.IsAbs", "path/filepath.Dir", "path/filepath.FromSlash",
	// Run loop of internal/mcpserver (slice S5b). The deadline of a call
	// needs a timeout context; the SDK logger is an explicit discard handler
	// (design note 11.6); os.LookupEnv is allowed by name here but is
	// restricted by lookupEnvReason to one literal call (section 12).
	"context.WithTimeout", "(context.Context).Done", "(context.Context).Err",
	"log/slog.New", "var log/slog.DiscardHandler",
	"os.LookupEnv",
}

// lookupEnvName is the one environment variable the MCP packages may read.
const lookupEnvName = "MCPGODEBUG"

// lookupEnvReason returns why one use of os.LookupEnv is refused, or "". The
// only accepted use is the direct call os.LookupEnv("MCPGODEBUG") (a string
// literal, one argument) in package internal/mcpserver (design note section
// 12: the refusal of a set MCPGODEBUG is the single environment read of the
// M4 packages). A call with another name or a non-literal argument, a
// function value (alias), a parenthesised call and a use in any other package
// are all refused. okCall holds the identifiers of the accepted calls.
func lookupEnvReason(module, path string, id *ast.Ident, okCall map[*ast.Ident]bool) string {
	switch {
	case path != module+"/internal/mcpserver":
		return "os.LookupEnv is allowed only in internal/mcpserver"
	case !okCall[id]:
		return "os.LookupEnv may only be called directly as os.LookupEnv(\"" + lookupEnvName + "\")"
	}
	return ""
}

// lookupEnvCalls finds the direct calls os.LookupEnv("MCPGODEBUG") among the
// files and returns the identifier of each (the function name in the call).
func lookupEnvCalls(files []*ast.File, info *types.Info) map[*ast.Ident]bool {
	ok := map[*ast.Ident]bool{}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			call, isCall := n.(*ast.CallExpr)
			if !isCall || len(call.Args) != 1 || call.Ellipsis.IsValid() {
				return true
			}
			var id *ast.Ident
			switch fn := call.Fun.(type) {
			case *ast.SelectorExpr:
				id = fn.Sel
			case *ast.Ident:
				id = fn
			}
			if id == nil {
				return true
			}
			if fnObj, isFunc := info.Uses[id].(*types.Func); !isFunc || fnObj.FullName() != "os.LookupEnv" {
				return true
			}
			if lit, isLit := call.Args[0].(*ast.BasicLit); isLit && lit.Kind == token.STRING && lit.Value == strconv.Quote(lookupEnvName) {
				ok[id] = true
			}
			return true
		})
	}
	return ok
}

// callee is one recorded function, method or function variable.
type callee struct {
	// name is the FullName form, "<pkg>.<name>" for a function variable,
	// "var <pkg>.<name>" for any other package-level variable,
	// "(local-iface).<Name>" for a method of an interface declared in a
	// guarded package, or "builtin.<name>" for print and println.
	name string
	// pkg is the import path of the declaring package ("" for builtins
	// such as (error).Error).
	pkg string
	// iface is true for a method of an interface type (any package).
	iface bool
}

// isStd reports whether an import path belongs to the standard library
// (its first element has no dot), the builtin universe included.
func isStd(pkg string) bool {
	first, _, _ := strings.Cut(pkg, "/")
	return !strings.Contains(first, ".")
}

// denyReason returns why c is refused, or "". path is the guarded
// package that uses c.
func denyReason(module, path string, c callee) string {
	repoWriters := []string{module + "/internal/safeio.WriteFile", module + "/internal/safeio.CreateTree", module + "/internal/scaffold.Create",
		// Functions that take a workspace root and open files under it
		// (M4-S4 commit 2): the MCP packages use scenario.ValidateStatic.
		module + "/internal/scenario.Validate", module + "/internal/scenario.LoadFile", module + "/internal/scenario.ReadDARs"}
	switch {
	case slices.Contains(deniedPackages, c.pkg) || strings.HasPrefix(c.pkg, "net/http/") || strings.HasPrefix(c.pkg, "golang.org/x/sys/"):
		return "package " + c.pkg + " is denied"
	case slices.Contains(deniedNames, c.name) || slices.Contains(repoWriters, c.name):
		return "name is denied"
	case slices.ContainsFunc(deniedPrefixes, func(p string) bool { return strings.HasPrefix(c.name, p) }):
		return "name prefix is denied"
	case slices.Contains(mcpfsOnlyNames, c.name) && path != module+"/internal/mcpfs":
		return "allowed only in package internal/mcpfs"
	case c.pkg == module+"/internal/safeio" && path != module+"/internal/mcpfs":
		return "internal/safeio may be called only from internal/mcpfs"
	case strings.HasPrefix(c.name, "(*os.Root)."):
		return "no method of *os.Root is allowed"
	}
	nameLayerPkgs := []string{"os", "os/exec", "syscall", "io/ioutil", module + "/internal/safeio", module + "/internal/scaffold"}
	base := c.name[strings.LastIndex(c.name, ".")+1:]
	if strings.HasPrefix(c.name, "(") && slices.Contains(anyReceiverDenied, base) {
		return "method " + base + " moves bytes to or from any io.Writer or io.Reader"
	}
	if c.iface && slices.Contains(ifaceWriterNames, base) {
		return "writer-like interface method " + base
	}
	if (slices.Contains(nameLayerPkgs, c.pkg) || strings.HasPrefix(c.pkg, "golang.org/x/sys/")) && slices.Contains(writerLikeNames, base) {
		return "writer-like name " + base + " (name layer)"
	}
	return ""
}

// stdAllowed reports whether a standard-library callee is read-only.
func stdAllowed(c callee) bool {
	return slices.Contains(stdAllowedPackages, c.pkg) || slices.Contains(stdAllowedNames, c.name)
}

// g2Scan type-checks one guarded package and returns its callees and the
// import and deny violations. guarded tells whether an import path is a
// guarded package (calls into those are scanned there, not recorded).
func g2Scan(module, path string, fset *token.FileSet, files []*ast.File, imp types.Importer, guarded func(string) bool) (map[string]callee, []string, error) {
	var viols []string
	for _, f := range files {
		for _, is := range f.Imports {
			p, err := strconv.Unquote(is.Path.Value)
			if err != nil || slices.Contains(bannedImports, p) || strings.HasPrefix(p, "golang.org/x/sys/") {
				viols = append(viols, "import "+p+" in "+fset.Position(is.Pos()).Filename)
			}
		}
	}
	info := &types.Info{Uses: map[*ast.Ident]types.Object{}}
	conf := types.Config{Importer: imp}
	if _, err := conf.Check(path, fset, files, info); err != nil {
		return nil, nil, err
	}
	callees := map[string]callee{}
	// refused collects each root-chooser violation once, however many
	// times the name is used.
	refused := map[string]bool{}
	okLookup := lookupEnvCalls(files, info)
	for id, obj := range info.Uses {
		var c callee
		switch o := obj.(type) {
		case *types.Func:
			o = o.Origin()
			c.iface = isIfaceMethod(o)
			c.name = o.FullName()
			if c.name == "os.LookupEnv" {
				if why := lookupEnvReason(module, path, id, okLookup); why != "" {
					refused["denied: os.LookupEnv: "+why] = true
				}
			}
			if why := rootChooserReason(module, path, c.name); why != "" {
				refused["denied: "+c.name+": "+why] = true
			}
			if o.Pkg() != nil {
				if guarded(o.Pkg().Path()) {
					if !c.iface {
						continue
					}
					// A method of an interface declared in a guarded
					// package: the concrete callee is unknown, so the
					// method is recorded by name (MEDIUM-1 item 1).
					c.name = "(local-iface)." + o.Name()
					c.pkg = "local-iface"
					break
				}
				c.pkg = o.Pkg().Path()
			}
		case *types.Var:
			// A package-level variable declared elsewhere: of function
			// type it is recorded like a function, otherwise as
			// "var <pkg>.<name>" (MEDIUM-1 item 2, os.Stdout and friends).
			if o.Pkg() != nil && o.Parent() == o.Pkg().Scope() {
				if why := rootChooserReason(module, path, o.Pkg().Path()+"."+o.Name()); why != "" {
					refused["denied: "+o.Pkg().Path()+"."+o.Name()+": "+why] = true
				}
			}
			if o.Pkg() == nil || guarded(o.Pkg().Path()) || o.Parent() != o.Pkg().Scope() {
				continue
			}
			c = callee{name: o.Pkg().Path() + "." + o.Name(), pkg: o.Pkg().Path()}
			if _, isFunc := o.Type().Underlying().(*types.Signature); !isFunc {
				c.name = "var " + c.name
			}
		case *types.Builtin:
			// print and println write to stderr (MEDIUM-1 item 5).
			if o.Name() != "print" && o.Name() != "println" {
				continue
			}
			c = callee{name: "builtin." + o.Name(), pkg: "builtin"}
		default:
			continue
		}
		callees[c.name] = c
	}
	for _, c := range callees {
		if why := denyReason(module, path, c); why != "" {
			viols = append(viols, "denied: "+c.name+": "+why)
		} else if c.pkg != "local-iface" && isStd(c.pkg) && !stdAllowed(c) {
			// A "(local-iface)." name is not a standard-library name; its
			// calls.txt line is the review point.
			viols = append(viols, "not on the read-only standard-library allowlist: "+c.name)
		}
	}
	for v := range refused {
		viols = append(viols, v)
	}
	sort.Strings(viols)
	return callees, viols, nil
}

// isIfaceMethod reports whether f is a method of an interface type
// (named, anonymous or a type-parameter constraint).
func isIfaceMethod(f *types.Func) bool {
	sig, ok := f.Type().(*types.Signature)
	if !ok || sig.Recv() == nil {
		return false
	}
	t := sig.Recv().Type()
	if tp, isTP := t.(*types.TypeParam); isTP {
		t = tp.Constraint()
	}
	return types.IsInterface(t)
}

// g2Env is the listed packages and their export data.
type g2Env struct {
	module  string
	pkgs    []listPkg
	exports map[string]string
}

// newG2Env lists the guarded packages (with export data) on linux/amd64,
// plus the repository writers and standard packages the twins plant.
func newG2Env(t *testing.T) g2Env {
	t.Helper()
	root := moduleRoot(t)
	module := modulePath(t, root)
	pkgs, err := goList(root, listOpts{tgt: targets[0], export: true}, guardPattern, "./internal/safeio", "./internal/scaffold", "os", "reflect", "syscall", "io", "io/fs", "bytes", "strings", "encoding/json", "encoding/hex", "fmt")
	if err != nil {
		t.Fatal(err)
	}
	exports := map[string]string{}
	for _, p := range pkgs {
		exports[p.ImportPath] = p.Export
	}
	return g2Env{module: module, pkgs: pkgs, exports: exports}
}

// guarded reports whether path is a guarded package.
func (e g2Env) guarded(path string) bool { return strings.HasPrefix(path, e.module+"/internal/mcp") }

// scan parses the non-test files of p (plus extra planted sources) and
// runs g2Scan.
func (e g2Env) scan(t *testing.T, p listPkg, extra ...string) (map[string]callee, []string) {
	t.Helper()
	fset := token.NewFileSet()
	var files []*ast.File
	for _, name := range p.GoFiles {
		f, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	for i, src := range extra {
		f, err := parser.ParseFile(fset, "planted"+strconv.Itoa(i)+".go", src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		exp, ok := e.exports[path]
		if !ok || exp == "" {
			return nil, os.ErrNotExist
		}
		return os.Open(exp)
	})
	callees, viols, err := g2Scan(e.module, p.ImportPath, fset, files, imp, e.guarded)
	if err != nil {
		t.Fatalf("type-check %s: %v", p.ImportPath, err)
	}
	return callees, viols
}

// TestG2Calls is guard G2 over every guarded package.
func TestG2Calls(t *testing.T) {
	start := time.Now()
	env := newG2Env(t)
	all := map[string]bool{}
	n := 0
	for _, p := range env.pkgs {
		if !env.guarded(p.ImportPath) {
			continue
		}
		n++
		callees, viols := env.scan(t, p)
		for _, v := range viols {
			t.Errorf("G2 %s: %s", p.ImportPath, v)
		}
		// short is the guarded package without the module prefix
		// ("mcptools"); it keys every calls.txt line.
		short := strings.TrimPrefix(p.ImportPath, env.module+"/internal/")
		for name := range callees {
			// A non-function variable is its own line kind ("var <pkg>
			// <name>"); everything else is "call <pkg> <name>".
			if rest, isVar := strings.CutPrefix(name, "var "); isVar {
				all["var "+short+" "+rest] = true
			} else {
				all["call "+short+" "+name] = true
			}
		}
	}
	if n == 0 {
		t.Fatal("no guarded package found")
	}
	var got []string
	for l := range all {
		got = append(got, l)
	}
	sort.Strings(got)
	t.Logf("G2 over %d packages took %v", n, time.Since(start))
	if d := diffLines(readLines(t, "calls.txt"), got); len(d) > 0 {
		t.Errorf("testdata/calls.txt differs from the callees (review each line):\n%s\n\nexpected file body:\n%s",
			strings.Join(d, "\n"), strings.Join(got, "\n"))
	}
}

// TestG2Twins plants writers and other refused calls into internal/mcptools
// (in memory, during type checking) through plain, renamed and dot imports
// and a function-value alias, and checks each is denied by name.
func TestG2Twins(t *testing.T) {
	env := newG2Env(t)
	m := env.module
	var tools listPkg
	for _, p := range env.pkgs {
		if p.ImportPath == m+"/internal/mcptools" {
			tools = p
		}
	}
	if tools.ImportPath == "" {
		t.Fatal("internal/mcptools not listed")
	}
	twins := []struct {
		name, src, want string
	}{
		{"plain os.Truncate", "package mcptools\nimport \"os\"\nfunc zzTwin() { _ = os.Truncate(\"x\", 0) }\n", "os.Truncate"},
		{"plain os.Link", "package mcptools\nimport \"os\"\nfunc zzTwin() { _ = os.Link(\"x\", \"y\") }\n", "os.Link"},
		{"plain os.Chtimes", "package mcptools\nimport (\"os\"; \"time\")\nfunc zzTwin() { _ = os.Chtimes(\"x\", time.Time{}, time.Time{}) }\n", "os.Chtimes"},
		{"renamed os.MkdirAll", "package mcptools\nimport o \"os\"\nfunc zzTwin() { _ = o.MkdirAll(\"x\", 0o700) }\n", "os.MkdirAll"},
		{"dot os.CreateTemp", "package mcptools\nimport . \"os\"\nfunc zzTwin() { _, _ = CreateTemp(\"\", \"x\") }\n", "os.CreateTemp"},
		{"function-value alias os.Remove", "package mcptools\nimport \"os\"\nfunc zzTwin() { f := os.Remove; _ = f(\"x\") }\n", "os.Remove"},
		{"renamed safeio.WriteFile", "package mcptools\nimport s \"" + m + "/internal/safeio\"\nfunc zzTwin() { _ = s.WriteFile(\"x\", nil) }\n", m + "/internal/safeio.WriteFile"},
		{"dot safeio.WriteFile", "package mcptools\nimport . \"" + m + "/internal/safeio\"\nvar zzTwin = WriteFile\n", m + "/internal/safeio.WriteFile"},
		{"dot scaffold.Create", "package mcptools\nimport . \"" + m + "/internal/scaffold\"\nfunc zzTwin() { _, _ = Create(\".\", \"basic\", \"x\") }\n", m + "/internal/scaffold.Create"},
		{"(*os.Root).Create", "package mcptools\nimport \"os\"\nfunc zzTwin(r *os.Root) { _, _ = r.Create(\"x\") }\n", "(*os.Root).Create"},
		{"(*os.File).Write", "package mcptools\nimport \"os\"\nfunc zzTwin(f *os.File) { _, _ = f.Write(nil) }\n", "(*os.File).Write"},
		{"reflect Call", "package mcptools\nimport \"reflect\"\nfunc zzTwin(v reflect.Value) { _ = v.Call(nil) }\n", "(reflect.Value).Call"},
		{"syscall", "package mcptools\nimport \"syscall\"\nfunc zzTwin() { _ = syscall.Getpid() }\n", "syscall.Getpid"},
		// Twins of the #346 review, MEDIUM-1 (P1, P2, Q2-Q5) and LOW-1/2.
		// P1: a named local interface over os.Stdout; os.Stdout itself is
		// refused too, and the Write method through the interface is
		// refused separately so a handle from elsewhere is also caught.
		{"P1 local interface Write on os.Stdout", "package mcptools\nimport \"os\"\ntype zzW interface{ Write([]byte) (int, error) }\nfunc zzTwin() { var x zzW = os.Stdout; _, _ = x.Write(nil) }\n", "(local-iface).Write"},
		{"P1 os.Stdout variable", "package mcptools\nimport \"os\"\nfunc zzTwin() { var x interface{ Truncate(int64) error } = os.Stdout; _ = x.Truncate(0) }\n", "var os.Stdout"},
		{"P1 local interface Truncate", "package mcptools\ntype zzT interface{ Truncate(int64) error }\nfunc zzTwin(x zzT) { _ = x.Truncate(0) }\n", "(local-iface).Truncate"},
		{"P2 anonymous interface assertion, method value", "package mcptools\nfunc zzTwin(v any) { f := v.(interface{ Chmod(uint32) error }).Chmod; _ = f(0) }\n", "(local-iface).Chmod"},
		{"P2 type-parameter constraint", "package mcptools\nfunc zzTwin[T interface{ WriteString(string) (int, error) }](x T) { _, _ = x.WriteString(\"x\") }\n", "(local-iface).WriteString"},
		{"P2 io.Writer interface", "package mcptools\nimport \"io\"\nfunc zzTwin(w io.Writer) { _, _ = w.Write(nil) }\n", "(io.Writer).Write"},
		{"P2 os.Stderr", "package mcptools\nimport \"os\"\nvar zzTwin = os.Stderr\n", "var os.Stderr"},
		{"Q2 json.NewEncoder", "package mcptools\nimport (\"bytes\"; \"encoding/json\")\nfunc zzTwin(b *bytes.Buffer) { _ = json.NewEncoder(b).Encode(1) }\n", "encoding/json.NewEncoder"},
		{"Q2 hex.Dumper", "package mcptools\nimport (\"bytes\"; \"encoding/hex\")\nfunc zzTwin(b *bytes.Buffer) { _ = hex.Dumper(b) }\n", "encoding/hex.Dumper"},
		{"Q3 bytes.Buffer.WriteTo", "package mcptools\nimport (\"bytes\"; \"io\")\nfunc zzTwin(b *bytes.Buffer, w io.Writer) { _, _ = b.WriteTo(w) }\n", "(*bytes.Buffer).WriteTo"},
		{"Q3 strings.Reader.WriteTo", "package mcptools\nimport (\"io\"; \"strings\")\nfunc zzTwin(w io.Writer) { _, _ = strings.NewReader(\"x\").WriteTo(w) }\n", "(*strings.Reader).WriteTo"},
		{"Q4 reflect Method", "package mcptools\nimport \"reflect\"\nfunc zzTwin(v reflect.Value) { _ = v.Method(0) }\n", "(reflect.Value).Method"},
		{"Q4 reflect Interface", "package mcptools\nimport \"reflect\"\nfunc zzTwin(v reflect.Value) { _ = v.Field(0).Interface() }\n", "(reflect.Value).Interface"},
		{"Q4 reflect NewAt", "package mcptools\nimport \"reflect\"\nfunc zzTwin(v reflect.Value) { _ = reflect.NewAt(v.Type(), v.UnsafePointer()) }\n", "reflect.NewAt"},
		{"Q4 reflect Set", "package mcptools\nimport \"reflect\"\nfunc zzTwin(v reflect.Value) { v.SetInt(1) }\n", "(reflect.Value).SetInt"},
		{"Q5 println", "package mcptools\nfunc zzTwin() { println(\"x\") }\n", "builtin.println"},
		{"Q5 print", "package mcptools\nfunc zzTwin() { print(\"x\") }\n", "builtin.print"},
		{"LOW-1 (*os.Root).FS", "package mcptools\nimport \"os\"\nfunc zzTwin(r *os.Root) { _ = r.FS() }\n", "(*os.Root).FS"},
		{"LOW-1 io/fs.ReadDir", "package mcptools\nimport \"io/fs\"\nfunc zzTwin(f fs.FS) { _, _ = fs.ReadDir(f, \".\") }\n", "io/fs.ReadDir"},
		{"LOW-1 io/fs.WalkDir", "package mcptools\nimport \"io/fs\"\nfunc zzTwin(f fs.FS) { _ = fs.WalkDir(f, \".\", nil) }\n", "io/fs.WalkDir"},
		{"LOW-1 (*os.File).ReadDir", "package mcptools\nimport \"os\"\nfunc zzTwin(f *os.File) { _, _ = f.ReadDir(0) }\n", "(*os.File).ReadDir"},
		{"LOW-2 os.Stat outside mcpfs", "package mcptools\nimport \"os\"\nfunc zzTwin() { _, _ = os.Stat(\"/proc/self/environ\") }\n", "os.Stat"},
		{"M4-S4 scenario.Validate (takes a root)", "package mcptools\nimport \"github.com/spinnaker-wind/canton-dx/internal/scenario\"\nfunc zzTwin(d scenario.Document) { _ = scenario.Validate(d, \"/etc\") }\n", m + "/internal/scenario.Validate"},
		{"M4-S4 scenario.LoadFile (opens a path)", "package mcptools\nimport \"github.com/spinnaker-wind/canton-dx/internal/scenario\"\nfunc zzTwin() { _, _ = scenario.LoadFile(\"/etc\", \"passwd\", scenario.YAMLLoader{}) }\n", m + "/internal/scenario.LoadFile"},
		{"M4-S4 scenario.ReadDARs (opens DARs)", "package mcptools\nimport \"github.com/spinnaker-wind/canton-dx/internal/scenario\"\nfunc zzTwin(d scenario.Document) { _, _ = scenario.ReadDARs(d, \"/etc\") }\n", m + "/internal/scenario.ReadDARs"},
		{"D13 os.OpenRoot anywhere (M4-S4 LOW-3)", "package mcptools\nimport \"os\"\nfunc zzTwin() { _, _ = os.OpenRoot(\".\") }\n", "os.OpenRoot"},
		// M4-S4 follow-up (#351 MEDIUM-2): the probe of the review, and the
		// other ways to reach the same two names.
		{"MEDIUM-2 probe: mcpfs.SafeReader reads /etc/hostname", "package mcptools\nimport \"" + m + "/internal/mcpfs\"\nfunc zzTwin() { _, _ = mcpfs.SafeReader(\"/etc\", \"hostname\", 4096) }\n", m + "/internal/mcpfs.SafeReader"},
		{"MEDIUM-2 probe: mcpfs.Open on a chosen root", "package mcptools\nimport \"" + m + "/internal/mcpfs\"\nfunc zzTwin() { w, _ := mcpfs.Open(\"/etc\", mcpfs.SafeReader); _, _ = w.ReadFile(\"hostname\", 4096) }\n", m + "/internal/mcpfs.Open"},
		{"MEDIUM-2 the same probe also names SafeReader", "package mcptools\nimport \"" + m + "/internal/mcpfs\"\nfunc zzTwin() { w, _ := mcpfs.Open(\"/etc\", mcpfs.SafeReader); _, _ = w.ReadFile(\"hostname\", 4096) }\n", m + "/internal/mcpfs.SafeReader"},
		{"MEDIUM-2 renamed import", "package mcptools\nimport f \"" + m + "/internal/mcpfs\"\nfunc zzTwin() { _, _ = f.Open(\"/etc\", f.SafeReader) }\n", m + "/internal/mcpfs.Open"},
		{"MEDIUM-2 dot import", "package mcptools\nimport . \"" + m + "/internal/mcpfs\"\nvar zzTwin = SafeReader\n", m + "/internal/mcpfs.SafeReader"},
		{"MEDIUM-2 function-value alias of Open", "package mcptools\nimport \"" + m + "/internal/mcpfs\"\nfunc zzTwin() { o := mcpfs.Open; _, _ = o(\"/etc\", nil) }\n", m + "/internal/mcpfs.Open"},
	}
	for _, tw := range twins {
		t.Run(tw.name, func(t *testing.T) {
			_, viols := env.scan(t, tools, tw.src)
			if !slices.ContainsFunc(viols, func(v string) bool { return strings.HasPrefix(v, "denied: "+tw.want+":") }) {
				t.Errorf("planted %s not denied; violations: %q", tw.want, viols)
			}
		})
	}
	// The mcpfs-only names: a planted package with the import path of
	// internal/mcpfs (no real files needed) may call os.Stat and
	// os.SameFile, may call safeio.ReadFileNoHardLink, and is refused os.OpenRoot,
	// os.OpenInRoot and every *os.Root method even there (M4-S4: LOW-3).
	t.Run("mcpfs-only names", func(t *testing.T) {
		fake := listPkg{ImportPath: m + "/internal/mcpfs"}
		_, viols := env.scan(t, fake, "package mcpfs\nimport (\"os\"; s \""+m+"/internal/safeio\")\nfunc zzOK() { a, _ := os.Stat(\".\"); b, _ := os.Stat(\"..\"); _ = os.SameFile(a, b); _, _ = s.ReadFileNoHardLink(\".\", \"x\", 1) }\n")
		if len(viols) != 0 {
			t.Errorf("mcpfs read calls refused: %q", viols)
		}
		_, viols = env.scan(t, fake, "package mcpfs\nimport \"os\"\nfunc zzBad(r *os.Root) { _, _ = os.OpenRoot(\".\"); _, _ = os.OpenInRoot(\".\", \"x\"); _, _ = r.Open(\"x\"); _ = r.Close(); _ = r.FS() }\n")
		for _, want := range []string{"os.OpenRoot", "os.OpenInRoot", "(*os.Root).Open", "(*os.Root).Close", "(*os.Root).FS"} {
			if !slices.ContainsFunc(viols, func(v string) bool { return strings.HasPrefix(v, "denied: "+want+":") }) {
				t.Errorf("%s not denied in mcpfs; violations: %q", want, viols)
			}
		}
	})
	// M4-S5b: os.LookupEnv is the single environment read, in internal/mcpserver
	// only, as the literal call os.LookupEnv("MCPGODEBUG") (design note
	// section 12). Failing twins for every other form.
	t.Run("os.LookupEnv rule", func(t *testing.T) {
		fake := listPkg{ImportPath: m + "/internal/mcpserver"}
		_, viols := env.scan(t, fake, "package mcpserver\nimport \"os\"\nfunc zzOK() bool { _, set := os.LookupEnv(\"MCPGODEBUG\"); return set }\n")
		if len(viols) != 0 {
			t.Errorf("the one allowed call was refused: %q", viols)
		}
		bad := map[string]string{
			"another name":              "package mcpserver\nimport \"os\"\nfunc zzBad() { _, _ = os.LookupEnv(\"HOME\") }\n",
			"a variable argument":       "package mcpserver\nimport \"os\"\nfunc zzBad(name string) { _, _ = os.LookupEnv(name) }\n",
			"a constant argument":       "package mcpserver\nimport \"os\"\nconst zzN = \"MCPGODEBUG\"\nfunc zzBad() { _, _ = os.LookupEnv(zzN) }\n",
			"a raw string":              "package mcpserver\nimport \"os\"\nfunc zzBad() { _, _ = os.LookupEnv(`MCPGODEBUG`) }\n",
			"a function-value alias":    "package mcpserver\nimport \"os\"\nfunc zzBad() { f := os.LookupEnv; _, _ = f(\"MCPGODEBUG\") }\n",
			"a parenthesised call":      "package mcpserver\nimport \"os\"\nfunc zzBad() { _, _ = (os.LookupEnv)(\"MCPGODEBUG\") }\n",
			"a dot import, other name":  "package mcpserver\nimport . \"os\"\nfunc zzBad() { _, _ = LookupEnv(\"PATH\") }\n",
			"a second call, other name": "package mcpserver\nimport \"os\"\nfunc zzBad() { _, _ = os.LookupEnv(\"MCPGODEBUG\"); _, _ = os.LookupEnv(\"PATH\") }\n",
		}
		for name, src := range bad {
			_, viols := env.scan(t, fake, src)
			if !slices.ContainsFunc(viols, func(v string) bool { return strings.HasPrefix(v, "denied: os.LookupEnv:") }) {
				t.Errorf("%s: os.LookupEnv not denied; violations: %q", name, viols)
			}
		}
		// Every other environment reader stays off the allowlist.
		for _, fn := range []string{"os.Getenv(\"MCPGODEBUG\")", "len(os.Environ())"} {
			_, viols := env.scan(t, fake, "package mcpserver\nimport \"os\"\nfunc zzBad() { _ = "+fn+" }\n")
			if len(viols) == 0 {
				t.Errorf("%s was not refused", fn)
			}
		}
		// The allowed literal call is refused in any other guarded package.
		_, viols = env.scan(t, tools, "package mcptools\nimport \"os\"\nfunc zzBad() { _, _ = os.LookupEnv(\"MCPGODEBUG\") }\n")
		if !slices.ContainsFunc(viols, func(v string) bool { return strings.HasPrefix(v, "denied: os.LookupEnv:") }) {
			t.Errorf("os.LookupEnv(\"MCPGODEBUG\") in internal/mcptools not denied: %q", viols)
		}
	})
	// M4-S4 (#348 MEDIUM-1): internal/safeio is refused in every other
	// guarded package, even though mcpfs may call it; os.Lstat and the
	// reflect pair that read a link count are no longer allowed anywhere.
	t.Run("safeio outside mcpfs, dropped names nowhere", func(t *testing.T) {
		for name, src := range map[string]string{
			m + "/internal/safeio.ReadFile":           "package mcptools\nimport s \"" + m + "/internal/safeio\"\nfunc zzTwin() { _, _ = s.ReadFile(\"/etc\", \"passwd\", 1) }\n",
			m + "/internal/safeio.ReadFileNoHardLink": "package mcptools\nimport s \"" + m + "/internal/safeio\"\nfunc zzTwin() { _, _ = s.ReadFileNoHardLink(\"/etc\", \"passwd\", 1) }\n",
		} {
			_, viols := env.scan(t, tools, src)
			if !slices.ContainsFunc(viols, func(v string) bool { return strings.HasPrefix(v, "denied: "+name+":") }) {
				t.Errorf("%s not denied outside mcpfs; violations: %q", name, viols)
			}
		}
		for name, src := range map[string]string{
			"os.Lstat":                    "package mcpfs\nimport \"os\"\nfunc zzTwin() { _, _ = os.Lstat(\".\") }\n",
			"(reflect.Value).FieldByName": "package mcpfs\nimport \"reflect\"\nfunc zzTwin(v reflect.Value) { _ = v.FieldByName(\"x\") }\n",
			"(reflect.Value).Uint":        "package mcpfs\nimport \"reflect\"\nfunc zzTwin(v reflect.Value) { _ = v.Uint() }\n",
		} {
			_, viols := env.scan(t, listPkg{ImportPath: m + "/internal/mcpfs"}, src)
			if !slices.Contains(viols, "not on the read-only standard-library allowlist: "+name) {
				t.Errorf("%s not refused in mcpfs; violations: %q", name, viols)
			}
		}
	})
	// M4-S4 (#348 LOW-4): process-state and write-class names are refused
	// on any interface receiver.
	t.Run("interface process-state names", func(t *testing.T) {
		for _, name := range []string{"Chdir", "Fd", "Sync", "Truncate", "Chmod", "Chown", "Chtimes", "Mkdir", "Remove", "Rename"} {
			src := "package mcptools\ntype zzI interface{ " + name + "() }\nfunc zzTwin(x zzI) { x." + name + "() }\n"
			_, viols := env.scan(t, tools, src)
			if !slices.ContainsFunc(viols, func(v string) bool { return strings.HasPrefix(v, "denied: (local-iface)."+name+":") }) {
				t.Errorf("(local-iface).%s not denied; violations: %q", name, viols)
			}
		}
	})
	// M4-S4 follow-up (#351 MEDIUM-2): the root choosers are refused in the
	// adapter package as well, are allowed inside internal/mcpfs (which
	// defines them), and an ordinary mcpfs reference stays allowed. The
	// planted package for mcpfs defines its own Open and SafeReader, so the
	// type check needs no real files.
	t.Run("root choosers outside mcpfs only", func(t *testing.T) {
		src := "package mcpserver\nimport \"" + m + "/internal/mcpfs\"\nfunc zzTwin() { _, _ = mcpfs.Open(\"/etc\", mcpfs.SafeReader) }\n"
		_, viols := env.scan(t, listPkg{ImportPath: m + "/internal/mcpserver"}, src)
		for _, name := range []string{"Open", "SafeReader"} {
			if !slices.ContainsFunc(viols, func(v string) bool { return strings.HasPrefix(v, "denied: "+m+"/internal/mcpfs."+name+":") }) {
				t.Errorf("%s not denied in internal/mcpserver; violations: %q", name, viols)
			}
		}
		own := "package mcpfs\ntype Reader func(string) error\nvar SafeReader Reader\nfunc Open(r Reader) {}\nfunc zzOK() { Open(SafeReader) }\n"
		if _, viols := env.scan(t, listPkg{ImportPath: m + "/internal/mcpfs"}, own); len(viols) != 0 {
			t.Errorf("internal/mcpfs refused its own Open and SafeReader: %q", viols)
		}
		// Other mcpfs names (the error kinds, CheckPath, the Workspace
		// methods) are not root choosers and stay unrecorded and allowed.
		ok := "package mcptools\nimport \"" + m + "/internal/mcpfs\"\nfunc zzOK(w *mcpfs.Workspace) error { _, err := w.ReadFile(\"a.json\", 1); if err != nil { return err }; return mcpfs.CheckPath(\"a.json\") }\n"
		if _, viols := env.scan(t, tools, ok); len(viols) != 0 {
			t.Errorf("an ordinary Workspace use was refused: %q", viols)
		}
	})
	// The per-package record: the same callee in two packages is two lines.
	t.Run("per-package keys", func(t *testing.T) {
		got := map[string]bool{}
		for _, line := range readLines(t, "calls.txt") {
			kind, rest, _ := strings.Cut(line, " ")
			pkg, _, _ := strings.Cut(rest, " ")
			if kind != "call" && kind != "var" || pkg == "" || strings.Contains(pkg, ".") || strings.Contains(pkg, "(") {
				t.Errorf("calls.txt line is not '<call|var> <package> <name>': %q", line)
			}
			got[pkg] = true
		}
		if !got["mcptools"] || !got["mcpfs"] {
			t.Errorf("calls.txt has no section for mcptools or mcpfs: %v", got)
		}
	})
	// An unlisted reflect name is refused now that reflect is not allowed
	// wholesale.
	t.Run("unlisted reflect name", func(t *testing.T) {
		_, viols := env.scan(t, tools, "package mcptools\nimport \"reflect\"\nfunc zzTwin(v reflect.Value) { _ = v.NumMethod() }\n")
		if !slices.Contains(viols, "not on the read-only standard-library allowlist: (reflect.Value).NumMethod") {
			t.Errorf("NumMethod not refused; violations: %q", viols)
		}
	})
	// An allowed but unlisted standard-library call is a calls.txt diff,
	// and a call outside the read-only allowlist is refused outright.
	t.Run("unlisted stdlib writer-free call", func(t *testing.T) {
		_, viols := env.scan(t, tools, "package mcptools\nimport \"fmt\"\nfunc zzTwin() { fmt.Println() }\n")
		if !slices.Contains(viols, "not on the read-only standard-library allowlist: fmt.Println") {
			t.Errorf("fmt.Println not refused; violations: %q", viols)
		}
	})
	t.Run("syscall import", func(t *testing.T) {
		_, viols := env.scan(t, tools, "package mcptools\nimport _ \"syscall\"\n")
		if !slices.ContainsFunc(viols, func(v string) bool { return strings.HasPrefix(v, "import syscall") }) {
			t.Errorf("syscall import not refused; violations: %q", viols)
		}
	})
}
