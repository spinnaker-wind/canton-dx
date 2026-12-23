// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpserver

// Guard G3: the SDK symbol and transport allowlist (design note section 13,
// Independent security review of S5a, LOW-2).
//
// What it guards. The official MCP SDK is large: it contains a client, an
// HTTP server (streamable and SSE), an OAuth helper, a transport that starts
// a child process, and more. The read-only server needs none of that. Guard
// G1 pins the import closure and G2 pins the functions called outside the
// SDK, but a future edit of internal/mcpserver could still reach for another
// SDK transport (a different way to receive requests, which would bypass
// the stdin cap and the stdout discipline) without adding an import. G3
// closes that: the non-test files of internal/mcpserver may use exactly the
// SDK symbols listed in testdata/sdk-symbols.txt, and never a symbol that
// matches the hard-deny list below, even if someone lists it.
//
// How it works, for readers new to Go tooling: the test parses the non-test
// files, type-checks them against the compiler's export data (the same
// method as guard G2), and walks the identifiers the type checker resolved.
// An identifier that resolves to something declared in the SDK module is
// written down as one line: "func (*mcp.Server).AddTool", "type
// mcp.StdioTransport", "field mcp.StdioTransport.MaxLineLength", and so on.
// Because the check is by resolved object and not by text, a renamed import
// or a dot import does not hide a symbol.
//
// Four rules, each with a failing twin (a planted source that must be
// refused) in TestG3Twins:
//
//  1. only the SDK packages mcp and jsonrpc may be imported;
//  2. every used SDK symbol is on the allowlist file (a new line is a reviewed
//     change; a missing line fails);
//  3. no used symbol matches the hard-deny list (commands, HTTP, SSE,
//     streamable, OAuth, clients, in-memory and logging transports, and the
//     features the server does not offer: resources, prompts, sampling,
//     roots, elicitation);
//  4. no type that can carry requests is declared or used except
//     mcp.StdioTransport: a type with a method Connect(ctx) (Connection, error)
//     is a transport, and so is a function that returns one.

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
)

// g3SDKModule is the module path of the official SDK.
const g3SDKModule = "github.com/modelcontextprotocol/go-sdk"

// g3AllowedPackages are the only SDK packages production code may import.
var g3AllowedPackages = []string{g3SDKModule + "/mcp", g3SDKModule + "/jsonrpc"}

// g3Denied are the hard-deny substrings of a symbol line, each with the
// reason shown in the failure. They apply even to a listed symbol.
var g3Denied = []struct{ part, why string }{
	{"Command", "a transport that starts a child process"},
	{"HTTP", "an HTTP transport or handler"},
	{"SSE", "a server-sent-events transport"},
	{"Streamable", "a streamable HTTP transport"},
	{"OAuth", "an authorization helper"},
	{"Auth", "an authorization helper"},
	{"Client", "the SDK client is not part of the server"},
	{"InMemory", "an in-memory transport (tests only)"},
	{"IOTransport", "a transport over arbitrary readers and writers"},
	{"LoggingTransport", "a transport that logs traffic"},
	{"Resource", "the server offers tools only"},
	{"Prompt", "the server offers tools only"},
	{"Sampling", "the server offers tools only"},
	{"Roots", "the server offers tools only"},
	{"Elicit", "the server offers tools only"},
	{"Logging", "the server offers tools only and writes no log messages"},
}

// g3DenyReason returns why a symbol line is refused by the hard-deny list,
// or "".
func g3DenyReason(line string) string {
	for _, d := range g3Denied {
		if strings.Contains(line, d.part) {
			return d.why + " (matches " + strconv.Quote(d.part) + ")"
		}
	}
	return ""
}

// g3Short drops the SDK module prefix from a path or a full name, so the
// lines read "mcp.Server".
func g3Short(s string) string { return strings.ReplaceAll(s, g3SDKModule+"/", "") }

// g3IsSDK reports whether a package path belongs to the SDK module.
func g3IsSDK(p string) bool { return p == g3SDKModule || strings.HasPrefix(p, g3SDKModule+"/") }

// g3HasConnect reports whether the type T (or *T) has a method
// Connect(context) (Connection, error), the shape of mcp.Transport.
func g3HasConnect(t types.Type) bool {
	ms := types.NewMethodSet(types.NewPointer(t))
	for i := 0; i < ms.Len(); i++ {
		f, ok := ms.At(i).Obj().(*types.Func)
		if !ok || f.Name() != "Connect" {
			continue
		}
		if sig, ok := f.Type().(*types.Signature); ok && sig.Params().Len() == 1 && sig.Results().Len() == 2 {
			return true
		}
	}
	return false
}

// g3Scan returns the sorted SDK symbols that the files use and the rule
// violations. A type-check failure is an error.
func g3Scan(path string, fset *token.FileSet, files []*ast.File, imp types.Importer) ([]string, []string, error) {
	var viols []string
	for _, f := range files {
		for _, is := range f.Imports {
			p, err := strconv.Unquote(is.Path.Value)
			if err != nil {
				viols = append(viols, "unreadable import in "+fset.Position(is.Pos()).Filename)
				continue
			}
			if g3IsSDK(p) && !slices.Contains(g3AllowedPackages, p) {
				viols = append(viols, "import "+g3Short(p)+": only mcp and jsonrpc of the SDK may be imported")
			}
		}
	}
	if len(viols) > 0 {
		return nil, viols, nil // rule 1; the rest needs a clean type check
	}
	info := &types.Info{Uses: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{}, Types: map[ast.Expr]types.TypeAndValue{}}
	conf := types.Config{Importer: imp}
	pkg, err := conf.Check(path, fset, files, info)
	if err != nil {
		return nil, nil, err
	}
	// owner finds the declaring struct of an SDK field use: through a
	// selector (x.F) or a composite literal key (T{F: v}).
	// Aliases (jsonrpc.Error, mcp.CallToolRequest) are resolved first, and an
	// instantiated generic type is named by its origin.
	namedOf := func(t types.Type) string {
		for {
			t = types.Unalias(t)
			if p, ok := t.(*types.Pointer); ok {
				t = p.Elem()
				continue
			}
			break
		}
		if n, ok := t.(*types.Named); ok && n.Obj().Pkg() != nil {
			o := n.Origin().Obj()
			return g3Short(o.Pkg().Path()) + "." + o.Name()
		}
		return ""
	}
	fieldLine := map[*ast.Ident]string{}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.SelectorExpr:
				if s := info.Selections[x]; s != nil && s.Kind() == types.FieldVal {
					if o := namedOf(s.Recv()); o != "" {
						fieldLine[x.Sel] = "field " + o + "." + x.Sel.Name
					}
				}
			case *ast.CompositeLit:
				o := namedOf(info.TypeOf(x))
				for _, e := range x.Elts {
					if kv, ok := e.(*ast.KeyValueExpr); ok && o != "" {
						if id, ok := kv.Key.(*ast.Ident); ok {
							fieldLine[id] = "field " + o + "." + id.Name
						}
					}
				}
			}
			return true
		})
	}
	set := map[string]bool{}
	for id, obj := range info.Uses {
		if obj.Pkg() == nil || !g3IsSDK(obj.Pkg().Path()) {
			continue
		}
		var line string
		switch o := obj.(type) {
		case *types.Func:
			line = "func " + g3Short(o.Origin().FullName())
			// A function that returns a transport is a way to get one.
			if sig, ok := o.Type().(*types.Signature); ok {
				for i := 0; i < sig.Results().Len(); i++ {
					rt := sig.Results().At(i).Type()
					if g3HasConnect(rt) && !strings.HasSuffix(namedOf(rt), "mcp.StdioTransport") && namedOf(rt) != "mcp.Server" {
						viols = append(viols, "transport rule: "+line+" returns a transport other than mcp.StdioTransport")
					}
				}
			}
		case *types.TypeName:
			line = "type " + g3Short(o.Pkg().Path()) + "." + o.Name()
			if g3HasConnect(o.Type()) && line != "type mcp.StdioTransport" && line != "type mcp.Transport" {
				viols = append(viols, "transport rule: "+line+" can carry requests; only mcp.StdioTransport is allowed")
			}
		case *types.Var:
			if o.IsField() {
				l, ok := fieldLine[id]
				if !ok {
					viols = append(viols, "field use without an owner type: "+o.Name()+" at "+fset.Position(id.Pos()).String())
					continue
				}
				line = l
			} else {
				line = "var " + g3Short(o.Pkg().Path()) + "." + o.Name()
			}
		case *types.Const:
			line = "const " + g3Short(o.Pkg().Path()) + "." + o.Name()
		default:
			continue
		}
		set[line] = true
	}
	// Types declared in this package: none may be a transport.
	for _, name := range pkg.Scope().Names() {
		if tn, ok := pkg.Scope().Lookup(name).(*types.TypeName); ok && g3HasConnect(tn.Type()) {
			viols = append(viols, "transport rule: type "+name+" declared in "+path+" has a Connect method")
		}
	}
	var syms []string
	for l := range set {
		syms = append(syms, l)
		if why := g3DenyReason(l); why != "" {
			viols = append(viols, "denied: "+l+": "+why)
		}
	}
	sort.Strings(syms)
	sort.Strings(viols)
	return syms, viols, nil
}

// scanG3 parses the non-test files of p plus planted sources and runs g3Scan.
func (e g2Env) scanG3(t *testing.T, p listPkg, extra ...string) ([]string, []string) {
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
	syms, viols, err := g3Scan(p.ImportPath, fset, files, imp)
	if err != nil {
		t.Fatalf("type-check %s: %v", p.ImportPath, err)
	}
	return syms, viols
}

// g3Package returns the listed internal/mcpserver package.
func (e g2Env) g3Package(t *testing.T) listPkg {
	t.Helper()
	for _, p := range e.pkgs {
		if p.ImportPath == e.module+"/internal/mcpserver" {
			return p
		}
	}
	t.Fatal("internal/mcpserver not listed")
	return listPkg{}
}

// TestG3SDKSymbols is guard G3 over the real package.
func TestG3SDKSymbols(t *testing.T) {
	env := newG2Env(t)
	syms, viols := env.scanG3(t, env.g3Package(t))
	for _, v := range viols {
		t.Errorf("G3: %s", v)
	}
	if len(syms) == 0 {
		t.Fatal("G3 found no SDK symbol; the scan is broken")
	}
	listed := readLines(t, "sdk-symbols.txt")
	for _, l := range listed {
		if why := g3DenyReason(l); why != "" {
			t.Errorf("testdata/sdk-symbols.txt lists a hard-denied symbol: %s: %s", l, why)
		}
	}
	if d := diffLines(listed, syms); len(d) > 0 {
		t.Errorf("testdata/sdk-symbols.txt differs from the SDK symbols used (review each line):\n%s\n\nexpected file body:\n%s",
			strings.Join(d, "\n"), strings.Join(syms, "\n"))
	}
}

// TestG3Twins plants each forbidden use into internal/mcpserver (in memory)
// and requires the matching rule to fire. A second table checks the rule can
// also be satisfied: the planted ordinary use is clean.
func TestG3Twins(t *testing.T) {
	env := newG2Env(t)
	pkg := env.g3Package(t)
	const sdk = "\"" + g3SDKModule + "/mcp\""
	head := "package mcpserver\nimport (\"context\"; m " + sdk + ")\nvar _ = context.Background\n"
	twins := []struct{ name, src, want string }{
		{"command transport", head + "var zzT = &m.CommandTransport{}\n", "denied: type mcp.CommandTransport"},
		{"SSE server transport", head + "var zzT = &m.SSEServerTransport{}\n", "denied: type mcp.SSEServerTransport"},
		{"SSE handler", head + "var zzT = m.NewSSEHandler\n", "denied: func mcp.NewSSEHandler"},
		{"streamable handler", head + "var zzT = m.NewStreamableHTTPHandler\n", "denied: func mcp.NewStreamableHTTPHandler"},
		{"streamable server transport", head + "var zzT = &m.StreamableServerTransport{}\n", "denied: type mcp.StreamableServerTransport"},
		{"io transport literal", head + "var zzT = &m.IOTransport{}\n", "denied: type mcp.IOTransport"},
		{"in-memory transports", head + "func zzT() { _, _ = m.NewInMemoryTransports() }\n", "denied: func mcp.NewInMemoryTransports"},
		{"logging transport", head + "var zzT = &m.LoggingTransport{}\n", "denied: type mcp.LoggingTransport"},
		{"client", head + "var zzT = m.NewClient\n", "denied: func mcp.NewClient"},
		{"resource feature", head + "func zzT(s *m.Server) { s.AddResource(nil, nil) }\n", "denied: func (*mcp.Server).AddResource"},
		{"prompt feature", head + "func zzT(s *m.Server) { s.AddPrompt(nil, nil) }\n", "denied: func (*mcp.Server).AddPrompt"},
		{"own transport type", head + "type zzOwn struct{}\nfunc (zzOwn) Connect(context.Context) (m.Connection, error) { return nil, nil }\n", "transport rule: type zzOwn"},
		{"SDK subpackage import", "package mcpserver\nimport _ \"" + g3SDKModule + "/auth\"\n", "import auth: only mcp and jsonrpc"},
		{"internal SDK subpackage import", "package mcpserver\nimport _ \"" + g3SDKModule + "/oauthex\"\n", "import oauthex: only mcp and jsonrpc"},
	}
	for _, tw := range twins {
		t.Run(tw.name, func(t *testing.T) {
			_, viols := env.scanG3(t, pkg, tw.src)
			if !slices.ContainsFunc(viols, func(v string) bool { return strings.HasPrefix(v, tw.want) }) {
				t.Errorf("planted use not refused with %q; violations: %q", tw.want, viols)
			}
		})
	}
	t.Run("an unlisted but harmless symbol is a diff against the file", func(t *testing.T) {
		syms, viols := env.scanG3(t, pkg, head+"func zzT(s *m.Server) { _ = s.Connect }\n")
		if len(viols) != 0 {
			t.Fatalf("violations: %q", viols)
		}
		if d := diffLines(readLines(t, "sdk-symbols.txt"), syms); !slices.Contains(d, "+ func (*mcp.Server).Connect") {
			t.Errorf("the new symbol is not reported as an addition: %q", d)
		}
	})
	t.Run("the deny list is not overridable by the file", func(t *testing.T) {
		if g3DenyReason("type mcp.CommandTransport") == "" || g3DenyReason("func (*mcp.Server).AddTool") != "" {
			t.Error("deny list: wrong answers")
		}
	})
	t.Run("a renamed import does not hide a symbol, and the plain use is clean", func(t *testing.T) {
		syms, viols := env.scanG3(t, pkg, head+"var zzT = m.StdioTransport{MaxLineLength: 1}\n")
		if len(viols) != 0 || !slices.Contains(syms, "field mcp.StdioTransport.MaxLineLength") {
			t.Errorf("syms/viols: %q %q", syms, viols)
		}
	})
}
