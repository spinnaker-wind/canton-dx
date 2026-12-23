// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpserver

// Guard G4, the rule for cmd/cdx/mcpcmd.go (design note sections 13 and
// 20.7.4; plan 4.6).
//
// Why a guard for one file. The command file is the HOST of the server: the
// one place that chooses the directory the file tools read (it calls
// mcpfs.Open, which takes any directory) and the one place that talks to the
// operating system for the server. Guard G2 covers the packages under
// internal/mcp... but not package main, which holds every other command of
// cdx, including the ones that start processes and talk to a ledger. G4 closes
// that gap without a whole-program call graph by bounding what the ENTRY FILE
// can reach: if mcpcmd.go can name nothing but a short, committed list, then
// "cdx mcp" cannot reach runner, ledger, lifecycle or os/exec from its own
// code.
//
// What it does. It type-checks the whole non-test package main of cmd/cdx
// (imports resolved from the export data "go list -export" reports, the same
// standard-library-only method as G2) and records every identifier that
// mcpcmd.go uses and that is declared elsewhere:
//
//   - in another package: functions and methods ("call"), package-level
//     variables ("var"), constants ("const") and named types ("type"), in
//     go/types FullName form without the module prefix;
//   - in another file of package main: its name ("main"), so the helpers the
//     command borrows (parseFlags, emit) are a named list and a call such as
//     runTestCmd is a visible diff;
//   - its imports ("import", and "import _" for the one blank import).
//
// The record must equal testdata/calls-cmd.txt exactly. A separate file from
// calls.txt on purpose: TestG2Calls compares calls.txt with the callees of the
// guarded packages and would fail on lines for a different file. Then:
//
//   - the imports may only be the allowed standard-library packages (context,
//     errors, flag, fmt, io, strings) and the allowed repository packages
//     (internal/mcpserver, mcppolicy, mcpfs, confine, exitcode, claims, and
//     earlyenv as a blank import); a hard-ban list names the ones the plan
//     forbids (internal/lifecycle, internal/backend, internal/runner,
//     internal/ledger, os, os/exec, net, net/http, syscall, unsafe, plugin,
//     io/ioutil, golang.org/x/sys) so the reason is in the message;
//   - a deny list refuses names of allowed packages that write to the
//     process's own standard output or read global state (fmt.Print*, fmt.Scan*,
//     the flag package's global functions and flag.CommandLine, the builtins
//     print and println): the command writes only to the writers it is given;
//   - no other non-test file of cmd/cdx may name mcpfs.Open or
//     mcpfs.SafeReader: mcpcmd.go is the only opener (independent security review LOW-A of PR 353,
//     G2's rootChoosers).
//
// Like G2 it is a detector, not a proof: the kernel filter of slice S10 is the
// proof. Twins (TestG4Twins) plant each refused thing into a copy of the
// command file (in memory; the repository is never written) and require the
// guard to report it.

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// g4File is the guarded file name inside cmd/cdx.
const g4File = "mcpcmd.go"

// g4StdAllowed are the standard-library packages mcpcmd.go may import.
var g4StdAllowed = []string{"context", "errors", "flag", "fmt", "io", "strings"}

// g4RepoAllowed are the repository packages (below internal/) it may import.
// mcppolicy and confine do not exist yet (slices S6 and S10); listing them
// here means those slices need no change to this guard to be called, but
// their calls still have to be listed in calls-cmd.txt.
var g4RepoAllowed = []string{"claims", "confine", "earlyenv", "exitcode", "mcpfs", "mcppolicy", "mcpserver"}

// g4Banned are the imports the plan names as forbidden for the entry file,
// with the reason shown in the message. Anything else not allowed is refused
// too, with a generic reason.
var g4Banned = []string{
	"os", "os/exec", "net", "net/http", "syscall", "unsafe", "plugin", "io/ioutil",
	"/internal/lifecycle", "/internal/backend", "/internal/runner", "/internal/ledger",
}

// g4Denied are names of allowed packages that are still refused: they write
// to the process's standard output, read its standard input or use the flag
// package's process-global state.
var g4Denied = []string{
	"fmt.Print", "fmt.Printf", "fmt.Println", "fmt.Scan", "fmt.Scanf", "fmt.Scanln",
	"flag.Parse", "flag.Args", "flag.Arg", "flag.NArg", "flag.String", "flag.Bool", "flag.Int", "flag.Var", "flag.Func",
	"flag.Usage", "var flag.CommandLine", "var flag.Usage", "builtin.print", "builtin.println",
}

// g4Env is the listing of cmd/cdx with export data, built once per test run
// (it compiles the closure of cdx, which is cached by the go tool).
type g4Env struct {
	module  string
	main    listPkg
	exports map[string]string
}

var (
	g4Once sync.Once
	g4Val  g4Env
	g4Err  error
)

// newG4Env lists ./cmd/cdx and the packages the twins plant, with export data.
func newG4Env(t *testing.T) g4Env {
	t.Helper()
	g4Once.Do(func() {
		root := moduleRoot(t)
		module := modulePath(t, root)
		pkgs, err := goList(root, listOpts{tgt: targets[0], export: true}, "./cmd/cdx", "os", "os/exec", "net", "net/http", "strings", "io", "context", "errors", "flag", "fmt",
			"./internal/lifecycle", "./internal/ledger", "./internal/runner", "./internal/mcpfs", "./internal/mcpserver", "./internal/exitcode", "./internal/claims", "./internal/earlyenv")
		if err != nil {
			g4Err = err
			return
		}
		env := g4Env{module: module, exports: map[string]string{}}
		for _, p := range pkgs {
			env.exports[p.ImportPath] = p.Export
			if p.ImportPath == module+"/cmd/cdx" {
				env.main = p
			}
		}
		g4Val = env
	})
	if g4Err != nil {
		t.Fatal(g4Err)
	}
	if g4Val.main.ImportPath == "" {
		t.Fatal("cmd/cdx not listed")
	}
	return g4Val
}

// g4Result is what one scan found.
type g4Result struct {
	// lines is the record for calls-cmd.txt (kind and name, sorted by the
	// caller).
	lines []string
	// viols are the hard refusals, independent of the committed file.
	viols []string
}

// scan type-checks package main of cmd/cdx. override replaces the content of
// a file by base name; extra adds files that do not exist.
func (e g4Env) scan(t *testing.T, override, extra map[string]string) g4Result {
	t.Helper()
	fset := token.NewFileSet()
	var files []*ast.File
	parse := func(name string, src any) {
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	for _, name := range e.main.GoFiles {
		if src, ok := override[name]; ok {
			parse(name, src)
		} else {
			parse(filepath.Join(e.main.Dir, name), nil)
		}
	}
	isTest := func(n string) bool { return strings.HasSuffix(n, "_test.go") }
	// excludedExtra are planted files that the build of this platform would
	// leave out: they are checked like the real ignored files, not
	// type-checked with the package.
	var excludedExtra []string
	for name, src := range extra {
		if g4ExcludedByBuild(name, src) {
			excludedExtra = append(excludedExtra, name)
			continue
		}
		parse(name, src)
	}
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		exp, ok := e.exports[path]
		if !ok || exp == "" {
			return nil, os.ErrNotExist
		}
		return os.Open(exp)
	})
	info := &types.Info{Uses: map[*ast.Ident]types.Object{}}
	pkg, err := (&types.Config{Importer: imp}).Check(e.main.ImportPath, fset, files, info)
	if err != nil {
		t.Fatalf("type-check cmd/cdx: %v", err)
	}
	res := e.record(fset, files, info, pkg)
	// LOW-D: every non-test file of cmd/cdx that this build leaves out.
	var more []string
	for _, name := range e.main.IgnoredGoFiles {
		if isTest(name) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(e.main.Dir, name))
		if src, ok := extra[name]; ok {
			b, err = []byte(src), nil
		}
		if err != nil {
			more = append(more, "denied: "+name+" cannot be read: "+err.Error())
			continue
		}
		more = append(more, e.g4ExcludedScan(name, b)...)
	}
	for _, name := range excludedExtra {
		more = append(more, e.g4ExcludedScan(name, []byte(extra[name]))...)
	}
	res.viols = append(res.viols, more...)
	sort.Strings(res.viols)
	res.viols = slices.Compact(res.viols)
	return res
}

// g4ExcludedByBuild reports whether a planted file would be left out of the
// build of this platform: a GOOS or GOARCH suffix that is not this
// platform's, or a //go:build line (the twins use a tag nothing sets).
func g4ExcludedByBuild(name, src string) bool {
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "//go:build") || strings.HasPrefix(line, "// +build") {
			return true
		}
		if line != "" && !strings.HasPrefix(line, "//") {
			break
		}
	}
	base := strings.TrimSuffix(name, ".go")
	parts := strings.Split(base, "_")
	if len(parts) >= 2 {
		last := parts[len(parts)-1]
		if last == "test" && len(parts) >= 3 {
			last = parts[len(parts)-2]
			parts = parts[:len(parts)-1]
		}
		goos := map[string]bool{"aix": true, "android": true, "darwin": true, "dragonfly": true, "freebsd": true, "illumos": true, "ios": true, "js": true, "linux": true, "netbsd": true, "openbsd": true, "plan9": true, "solaris": true, "wasip1": true, "windows": true}
		goarch := map[string]bool{"386": true, "amd64": true, "arm": true, "arm64": true, "loong64": true, "mips": true, "ppc64": true, "ppc64le": true, "riscv64": true, "s390x": true, "wasm": true}
		if goos[last] && last != runtime.GOOS {
			return true
		}
		if goarch[last] && last != runtime.GOARCH {
			return true
		}
		if len(parts) >= 3 && goarch[last] && goos[parts[len(parts)-2]] && parts[len(parts)-2] != runtime.GOOS {
			return true
		}
	}
	return false
}

// short strips the module prefix from a name, so the committed file does not
// contain the module path.
func (e g4Env) short(s string) string { return strings.ReplaceAll(s, e.module+"/", "") }

// allowedPkg reports whether the import path may be imported by mcpcmd.go.
func (e g4Env) allowedPkg(path string) bool {
	if slices.Contains(g4StdAllowed, path) {
		return true
	}
	for _, r := range g4RepoAllowed {
		if path == e.module+"/internal/"+r {
			return true
		}
	}
	return false
}

// bannedReason returns the plan's reason when the path is one of the hard
// bans, or "".
func (e g4Env) bannedReason(path string) string {
	for _, b := range g4Banned {
		if path == b || strings.HasPrefix(path, "golang.org/x/sys/") ||
			(strings.HasPrefix(b, "/") && (path == e.module+b || strings.HasPrefix(path, e.module+b+"/"))) {
			return "banned for the entry file of cdx mcp"
		}
	}
	return ""
}

// record builds the result for the type-checked package.
func (e g4Env) record(fset *token.FileSet, files []*ast.File, info *types.Info, pkg *types.Package) g4Result {
	var res g4Result
	set := map[string]bool{}
	viol := map[string]bool{}
	// Imports of the guarded file.
	for _, f := range files {
		if filepath.Base(fset.Position(f.Pos()).Filename) != g4File {
			continue
		}
		for _, is := range f.Imports {
			p, err := strconv.Unquote(is.Path.Value)
			if err != nil {
				viol["unreadable import"] = true
				continue
			}
			blank := is.Name != nil && is.Name.Name == "_"
			switch {
			case e.bannedReason(p) != "":
				viol["import "+e.short(p)+": "+e.bannedReason(p)] = true
			case !e.allowedPkg(p):
				viol["import "+e.short(p)+": not on the allowed list"] = true
			}
			if blank && p != e.module+"/internal/earlyenv" {
				viol["blank import of "+e.short(p)+": only internal/earlyenv may be imported for its init"] = true
			}
			if blank {
				set["import _ "+e.short(p)] = true
			} else {
				set["import "+e.short(p)] = true
			}
		}
	}
	rootChoosers := []string{e.module + "/internal/mcpfs.Open", e.module + "/internal/mcpfs.SafeReader"}
	for id, obj := range info.Uses {
		pos := fset.Position(id.Pos())
		inCmd := filepath.Base(pos.Filename) == g4File
		// Name of the object in the "<pkg>.<name>" form used for the
		// root-chooser check, in every file.
		qual := ""
		if obj.Pkg() != nil && obj.Parent() == obj.Pkg().Scope() {
			qual = obj.Pkg().Path() + "." + obj.Name()
		}
		if f, ok := obj.(*types.Func); ok {
			qual = f.FullName()
		}
		if !inCmd {
			if slices.Contains(rootChoosers, qual) {
				viol["denied: "+e.short(qual)+" referenced in "+filepath.Base(pos.Filename)+": only "+g4File+" may choose the workspace root"] = true
			}
			continue
		}
		var kind, name, path string
		switch o := obj.(type) {
		case *types.PkgName:
			continue
		case *types.Builtin:
			if o.Name() == "print" || o.Name() == "println" {
				viol["denied: builtin."+o.Name()] = true
			}
			continue
		case *types.Func:
			o = o.Origin()
			kind, name = "call", o.FullName()
			if o.Pkg() != nil {
				path = o.Pkg().Path()
			}
			if sig, ok := o.Type().(*types.Signature); ok && sig.Recv() == nil && o.Pkg() == pkg {
				kind, name = "main", o.Name()
			} else if o.Pkg() == pkg {
				kind, name = "main", strings.TrimPrefix(strings.TrimPrefix(o.FullName(), pkg.Path()+"."), "(")
			}
		case *types.Var:
			if o.IsField() || o.Pkg() == nil || o.Parent() != o.Pkg().Scope() {
				continue
			}
			kind, name, path = "var", o.Pkg().Path()+"."+o.Name(), o.Pkg().Path()
			if o.Pkg() == pkg {
				kind, name = "main", o.Name()
			}
		case *types.Const:
			if o.Pkg() == nil || o.Parent() != o.Pkg().Scope() {
				continue
			}
			kind, name, path = "const", o.Pkg().Path()+"."+o.Name(), o.Pkg().Path()
			if o.Pkg() == pkg {
				kind, name = "main", o.Name()
			}
		case *types.TypeName:
			if o.Pkg() == nil || o.Parent() != o.Pkg().Scope() {
				continue
			}
			kind, name, path = "type", o.Pkg().Path()+"."+o.Name(), o.Pkg().Path()
			if o.Pkg() == pkg {
				kind, name = "main", o.Name()
			}
		default:
			continue
		}
		// Objects declared in the guarded file itself are not recorded.
		if path == pkg.Path() {
			if filepath.Base(fset.Position(obj.Pos()).Filename) == g4File {
				continue
			}
		} else if path != "" && !e.allowedPkg(path) {
			if r := e.bannedReason(path); r != "" {
				viol["denied: "+e.short(name)+": package "+e.short(path)+": "+r] = true
			} else {
				viol["denied: "+e.short(name)+": package "+e.short(path)+" is not on the allowed list"] = true
			}
		}
		shown := e.short(name)
		if slices.Contains(g4Denied, shown) || slices.Contains(g4Denied, kind+" "+shown) {
			viol["denied: "+shown] = true
		}
		set[kind+" "+shown] = true
	}
	for l := range set {
		res.lines = append(res.lines, l)
	}
	for v := range viol {
		res.viols = append(res.viols, v)
	}
	sort.Strings(res.lines)
	sort.Strings(res.viols)
	return res
}

// g4Problems returns every problem of a result: the hard refusals plus the
// diff against the committed record (a line only in the file is "-", only in
// the code is "+").
func g4Problems(res g4Result, committed []string) []string {
	return append(slices.Clone(res.viols), diffLines(committed, res.lines)...)
}

// TestG4Calls is guard G4 over the real cmd/cdx/mcpcmd.go.
func TestG4Calls(t *testing.T) {
	env := newG4Env(t)
	res := env.scan(t, nil, nil)
	if len(res.lines) == 0 {
		t.Fatal("G4 found nothing in " + g4File + ": the guard is vacuous")
	}
	if p := g4Problems(res, readLines(t, "calls-cmd.txt")); len(p) > 0 {
		t.Errorf("G4 over cmd/cdx/%s (review each line; the independent security reviewer reads changes of calls-cmd.txt in full):\n%s\n\nexpected file body:\n%s",
			g4File, strings.Join(p, "\n"), strings.Join(res.lines, "\n"))
	}
}

// g4Base is a minimal complete replacement for mcpcmd.go that every twin
// extends: it defines the one function main.go needs and uses only listed
// things.
const g4Head = "package main\n\nimport (\n\t\"io\"\n%s)\n\nfunc runMcpCmd(args []string, stdout, stderr io.Writer) int {\n%s\treturn 0\n}\n"

// twinSrc builds a replacement mcpcmd.go from extra import lines and body.
func twinSrc(imports, body string) string {
	return strings.Replace(strings.Replace(g4Head, "%s", imports, 1), "%s", body, 1)
}

// TestG4Twins plants each refused thing into a replacement of mcpcmd.go (or
// into another file of cmd/cdx) and requires the guard to report it. The
// first case is the baseline: the minimal replacement is clean apart from the
// committed lines it does not use.
func TestG4Twins(t *testing.T) {
	env := newG4Env(t)
	m := env.module
	committed := readLines(t, "calls-cmd.txt")
	// notReported is the set of "-" lines (lines in the file the twin does
	// not use) and is ignored: a twin must show a NEW problem.
	newProblems := func(res g4Result) []string {
		var out []string
		for _, p := range g4Problems(res, committed) {
			if !strings.HasPrefix(p, "- ") {
				out = append(out, p)
			}
		}
		return out
	}
	twins := []struct {
		name     string
		override string
		extra    map[string]string
		want     string
	}{
		{"baseline is clean", twinSrc("", ""), nil, ""},
		{"call runTestCmd", twinSrc("", "\treturn runTestCmd(args, stdout, stderr)\n"), nil, "+ main runTestCmd"},
		{"function value of runTestCmd", twinSrc("", "\tf := runTestCmd\n\t_ = f\n"), nil, "+ main runTestCmd"},
		{"call runMatrixCmd", twinSrc("", "\t_ = runMatrixCmd(args, stdout, stderr)\n"), nil, "+ main runMatrixCmd"},
		{"os/exec", twinSrc("\t\"os/exec\"\n", "\t_ = exec.Command(\"true\")\n"), nil, "import os/exec: banned"},
		{"os/exec dot import", twinSrc("\t. \"os/exec\"\n", "\t_ = Command(\"true\")\n"), nil, "import os/exec: banned"},
		{"os/exec renamed", twinSrc("\tx \"os/exec\"\n", "\t_ = x.Command(\"true\")\n"), nil, "import os/exec: banned"},
		{"os", twinSrc("\t\"os\"\n", "\t_ = os.Getenv(\"HOME\")\n"), nil, "import os: banned"},
		{"net/http", twinSrc("\t\"net/http\"\n", "\t_ = http.StatusOK\n"), nil, "import net/http: banned"},
		{"net", twinSrc("\t\"net\"\n", "\t_, _ = net.Listen(\"tcp\", \":0\")\n"), nil, "import net: banned"},
		{"ledger blank import", twinSrc("\t_ \""+m+"/internal/ledger\"\n", ""), nil, "import internal/ledger: banned"},
		{"lifecycle import", twinSrc("\t_ \""+m+"/internal/lifecycle\"\n", ""), nil, "import internal/lifecycle: banned"},
		{"runner import", twinSrc("\t_ \""+m+"/internal/runner\"\n", ""), nil, "import internal/runner: banned"},
		{"a blank import other than earlyenv", twinSrc("\t_ \""+m+"/internal/mcpfs\"\n", ""), nil, "blank import of internal/mcpfs"},
		{"fmt.Println", twinSrc("\t\"fmt\"\n", "\tfmt.Println(\"x\")\n"), nil, "denied: fmt.Println"},
		{"flag.Parse", twinSrc("\t\"flag\"\n", "\tflag.Parse()\n"), nil, "denied: flag.Parse"},
		{"flag.CommandLine", twinSrc("\t\"flag\"\n", "\t_ = flag.CommandLine\n"), nil, "denied: flag.CommandLine"},
		{"println builtin", twinSrc("", "\tprintln(\"x\")\n"), nil, "denied: builtin.println"},
		{"an unlisted mcpfs function", twinSrc("\tm \""+m+"/internal/mcpfs\"\n", "\t_, _ = m.ParseWorkspaceFlag(true, \"\")\n"), nil, "+ call internal/mcpfs.ParseWorkspaceFlag"},
		{"an unlisted server function", twinSrc("\t. \""+m+"/internal/mcpserver\"\n", "\t_ = Vocabulary()\n"), nil, "+ call internal/mcpserver.Vocabulary"},
		{"mcpfs.Open planted in another file", twinSrc("", ""), map[string]string{
			"zzplanted.go": "package main\n\nimport \"" + m + "/internal/mcpfs\"\n\nfunc zzPlanted() { _, _ = mcpfs.Open(\"/\", nil) }\n"}, "denied: internal/mcpfs.Open referenced in zzplanted.go"},
		{"mcpfs.Open planted in a file with a darwin suffix (LOW-D)", twinSrc("", ""), map[string]string{
			"zz_darwin.go": "package main\n\nimport \"" + m + "/internal/mcpfs\"\n\nfunc zzPlanted() { _, _ = mcpfs.Open(\"/\", nil) }\n"}, "referenced in zz_darwin.go"},
		{"a file with a darwin suffix that names nothing forbidden is still refused (LOW-D)", twinSrc("", ""), map[string]string{
			"zzquiet_darwin.go": "package main\n\nfunc zzQuiet() {}\n"}, "zzquiet_darwin.go is left out of this build"},
		{"mcpfs.Open planted in a file with a build tag nothing sets (LOW-D)", twinSrc("", ""), map[string]string{
			"zzextra.go": "//go:build cdxextra\n\npackage main\n\nimport \"" + m + "/internal/mcpfs\"\n\nfunc zzPlanted() { _, _ = mcpfs.Open(\"/\", nil) }\n"}, "referenced in zzextra.go"},
		{"mcpfs.SafeReader planted through a dot import in a // +build file (LOW-D)", twinSrc("", ""), map[string]string{
			"zzold.go": "// +build cdxextra\n\npackage main\n\nimport. \"" + m + "/internal/mcpfs\"\n\nvar zzPlanted = SafeReader\n"}, "internal/mcpfs.SafeReader referenced in zzold.go"},
		{"a build-tagged file that names nothing forbidden is still refused (LOW-D)", twinSrc("", ""), map[string]string{
			"zzquietextra.go": "//go:build cdxextra\n\npackage main\n\nfunc zzQuiet() {}\n"}, "zzquietextra.go is left out of this build"},
		{"mcpfs.SafeReader planted in another file", twinSrc("", ""), map[string]string{
			"zzplanted.go": "package main\n\nimport . \"" + m + "/internal/mcpfs\"\n\nvar zzPlanted = SafeReader\n"}, "denied: internal/mcpfs.SafeReader referenced in zzplanted.go"},
	}
	for _, tw := range twins {
		t.Run(tw.name, func(t *testing.T) {
			res := env.scan(t, map[string]string{g4File: tw.override}, tw.extra)
			got := newProblems(res)
			if tw.want == "" {
				if len(got) != 0 {
					t.Errorf("the baseline was reported: %q", got)
				}
				return
			}
			if !slices.ContainsFunc(got, func(p string) bool { return strings.Contains(p, tw.want) }) {
				t.Errorf("not reported: want a problem containing %q; got %q", tw.want, got)
			}
		})
	}
}

// TestG4CallsFileFormat: calls-cmd.txt holds only the line kinds the guard
// writes, and no module path.
func TestG4CallsFileFormat(t *testing.T) {
	for _, l := range readLines(t, "calls-cmd.txt") {
		kind, _, _ := strings.Cut(l, " ")
		if !slices.Contains([]string{"call", "var", "const", "type", "main", "import"}, kind) || strings.Contains(l, "github.com/spinnaker-wind") {
			t.Errorf("calls-cmd.txt line is not '<kind> <name>' without the module path: %q", l)
		}
	}
}

// g4PinnedExcluded are the non-test files of cmd/cdx that a build may leave
// out because of their GOOS suffix, and that are reviewed as part of the
// package on the platforms that build them. Any OTHER non-test file that the
// build leaves out (another GOOS suffix, or a build tag such as
// "//go:build cdxextra") is refused, because the type check of the current
// platform never sees it (independent security review S5c LOW-D).
var g4PinnedExcluded = []string{
	"testdpm_unix.go", "testdpm_other.go",
	"testproject_unix.go", "testproject_other.go",
	"testreport_unix.go", "testreport_other.go",
}

// g4ExcludedScan checks one file that the current build leaves out: it is
// refused unless pinned, and it may not name mcpfs.Open or mcpfs.SafeReader.
// The file is parsed, not type-checked (it may not even compile for this
// platform), so the names are resolved through the file's own import list:
// the local name of internal/mcpfs, a dot import of it, and the names "."
// and the full path are not needed because a selector is the only syntax.
func (e g4Env) g4ExcludedScan(name string, src []byte) []string {
	var out []string
	if !strings.HasSuffix(name, "_test.go") && !slices.Contains(g4PinnedExcluded, name) {
		out = append(out, "denied: "+name+" is left out of this build by a build constraint or GOOS suffix and is not pinned: guard G4 must see every non-test file of cmd/cdx")
	}
	if strings.HasSuffix(name, "_test.go") {
		return out
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return append(out, "denied: "+name+" cannot be parsed: "+err.Error())
	}
	local := map[string]bool{}
	dot := false
	for _, is := range f.Imports {
		p, err := strconv.Unquote(is.Path.Value)
		if err != nil || p != e.module+"/internal/mcpfs" {
			continue
		}
		switch {
		case is.Name == nil:
			local["mcpfs"] = true
		case is.Name.Name == ".":
			dot = true
		case is.Name.Name != "_":
			local[is.Name.Name] = true
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok && local[id.Name] && (x.Sel.Name == "Open" || x.Sel.Name == "SafeReader") {
				out = append(out, "denied: internal/mcpfs."+x.Sel.Name+" referenced in "+name+": only "+g4File+" may choose the workspace root")
			}
		case *ast.Ident:
			if dot && (x.Name == "Open" || x.Name == "SafeReader") {
				out = append(out, "denied: internal/mcpfs."+x.Name+" referenced in "+name+": only "+g4File+" may choose the workspace root")
			}
		}
		return true
	})
	return out
}
