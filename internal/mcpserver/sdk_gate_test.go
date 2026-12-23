// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpserver

// Slice S5a gates for the one new dependency of milestone M4, the official
// MCP Go SDK, at exactly v1.9.1. Two properties are enforced here, each
// with failing twins (a planted violation that the checker must report):
//
//   - TestSDKSingleImporter: only Go files in internal/mcpserver import the
//     SDK (independent security review intake condition 4; design note section 2.1). A second
//     importer anywhere in the repository fails.
//   - TestDependencyPins: go.mod and go.sum contain exactly what the independent security reviewer's
//     intake (report intake-mcp-go-sdk-v1.9.1-2026-12-14) lists, nothing
//     more (intake conditions 1 and 3; M4 plan decision D14).
//
// Both checkers are pure functions of file contents, so the twins run them
// on in-memory data and never write into the repository.

import (
	"bufio"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

// sdkImporterDir is the only directory whose Go files (production and test
// files) may import the SDK, relative to the module root, in slash form.
const sdkImporterDir = "internal/mcpserver"

// sdkImporters returns the slash-separated paths of every .go file in fsys
// that imports the SDK module or any package below it, and an error for a
// .go file that cannot be read or parsed (the gate fails closed: a file it
// cannot read could hide an import). Directories named .git are skipped;
// nothing else is skipped, on purpose: testdata directories, files with an
// unsatisfied build constraint and test files are all scanned, because a
// build tag or a testdata path must not be a way to hide an importer.
func sdkImporters(fsys fs.FS) ([]string, error) {
	var found []string
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") {
			return nil
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, data, parser.ImportsOnly)
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		for _, imp := range f.Imports {
			ip, uerr := strconv.Unquote(imp.Path.Value)
			if uerr != nil {
				return fmt.Errorf("%s: bad import literal %s", p, imp.Path.Value)
			}
			if ip == sdkModule || strings.HasPrefix(ip, sdkModule+"/") {
				found = append(found, p)
				break
			}
		}
		return nil
	})
	sort.Strings(found)
	return found, err
}

// stray returns the importers that are not directly inside
// [sdkImporterDir] (a file in a sub-directory of it is also stray).
func stray(importers []string) []string {
	var out []string
	for _, p := range importers {
		if path.Dir(p) != sdkImporterDir {
			out = append(out, p)
		}
	}
	return out
}

// TestSDKSingleImporter is the single-importer gate on the real tree.
func TestSDKSingleImporter(t *testing.T) {
	root := moduleRoot(t)
	importers, err := sdkImporters(os.DirFS(root))
	if err != nil {
		t.Fatal(err)
	}
	if s := stray(importers); len(s) > 0 {
		t.Errorf("only %s may import the MCP SDK; also imported by %q", sdkImporterDir, s)
	}
	// The gate is not vacuous: the adapter really imports the SDK.
	if !slices.Contains(importers, sdkImporterDir+"/server.go") {
		t.Errorf("%s/server.go does not import the SDK; importers found: %q", sdkImporterDir, importers)
	}
}

// TestSDKSingleImporterTwins plants a second importer in each place a
// careless change could put one and checks the gate reports it.
func TestSDKSingleImporterTwins(t *testing.T) {
	const imp = "package x\n\nimport \"" + sdkModule + "/mcp\"\n\nvar _ = mcp.NewServer\n"
	base := func() fstest.MapFS {
		return fstest.MapFS{
			sdkImporterDir + "/server.go":      {Data: []byte(imp)},
			sdkImporterDir + "/server_test.go": {Data: []byte(imp)},
			"internal/mcptools/ok.go":          {Data: []byte("package x\n")},
		}
	}
	// The baseline has no stray importer (the checker accepts the adapter).
	got, err := sdkImporters(base())
	if err != nil || len(stray(got)) != 0 || len(got) != 2 {
		t.Fatalf("baseline: importers %q stray %q err %v", got, stray(got), err)
	}
	twins := map[string]string{
		"second package":             "internal/mcptools/zz.go",
		"command package":            "cmd/cdx/zz.go",
		"test file elsewhere":        "internal/mcpfs/zz_test.go",
		"sub-directory of mcpserver": sdkImporterDir + "/testdata/probe/main.go",
		"testdata directory":         "internal/mcptools/testdata/zz.go",
		"tooling":                    "tooling/zz.go",
	}
	for name, file := range twins {
		t.Run(name, func(t *testing.T) {
			fsys := base()
			fsys[file] = &fstest.MapFile{Data: []byte(imp)}
			got, err := sdkImporters(fsys)
			if err != nil {
				t.Fatal(err)
			}
			if s := stray(got); !slices.Equal(s, []string{file}) {
				t.Errorf("planted importer %s not reported exactly; stray %q", file, s)
			}
		})
	}
	t.Run("renamed, blank and dot imports and sub-packages", func(t *testing.T) {
		for i, line := range []string{
			"import m \"" + sdkModule + "/mcp\"",
			"import _ \"" + sdkModule + "/mcp\"",
			"import . \"" + sdkModule + "/mcp\"",
			"import \"" + sdkModule + "/auth\"",
			"import \"" + sdkModule + "\"",
		} {
			fsys := base()
			fsys["internal/mcptools/zz.go"] = &fstest.MapFile{Data: []byte("package x\n\n" + line + "\n")}
			got, err := sdkImporters(fsys)
			if err != nil || !slices.Contains(stray(got), "internal/mcptools/zz.go") {
				t.Errorf("case %d (%s) not reported: %q err %v", i, line, got, err)
			}
		}
	})
	t.Run("a file with an unsatisfied build tag is still scanned", func(t *testing.T) {
		fsys := base()
		fsys["internal/mcptools/zz.go"] = &fstest.MapFile{Data: []byte("//go:build cdxdebug\n\n" + imp)}
		got, err := sdkImporters(fsys)
		if err != nil || !slices.Contains(stray(got), "internal/mcptools/zz.go") {
			t.Errorf("tagged importer not reported: %q err %v", got, err)
		}
	})
	t.Run("a lookalike module is not the SDK", func(t *testing.T) {
		fsys := base()
		fsys["internal/mcptools/zz.go"] = &fstest.MapFile{Data: []byte("package x\n\nimport _ \"github.com/modelcontextprotocol-ce/go-sdk/mcp\"\n")}
		got, _ := sdkImporters(fsys)
		if len(stray(got)) != 0 {
			t.Errorf("a lookalike path was counted as the SDK: %q (it is rejected by TestDependencyPins instead)", got)
		}
	})
	t.Run("an unparsable file fails closed", func(t *testing.T) {
		fsys := base()
		fsys["internal/mcptools/zz.go"] = &fstest.MapFile{Data: []byte("package")}
		if _, err := sdkImporters(fsys); err == nil {
			t.Error("an unparsable .go file did not produce an error")
		}
	})
}

// sdkPinnedModules is the closure of the SDK at v1.9.1 as the independent security reviewer's intake
// lists it, with the role each module plays in go.mod. It is the single
// source of truth of TestDependencyPins and is edited only by a new intake
// (intake condition 10: any other SDK version, or any change to the
// closure, needs a new intake).
var sdkPinnedModules = []struct {
	module, version string
	// direct is true for a require line without "// indirect".
	direct bool
	// goSumOnly is true for the modules that appear in go.sum but are not
	// required by go.mod (they are used only by SDK tests).
	goSumOnly bool
}{
	{sdkModule, "v1.9.1", true, false},
	{"github.com/google/jsonschema-go", "v0.4.3", false, false},
	{"github.com/segmentio/asm", "v1.1.3", false, false},
	{"github.com/segmentio/encoding", "v0.5.4", false, false},
	{"github.com/yosida95/uritemplate/v3", "v3.0.2", false, false},
	{"golang.org/x/oauth2", "v0.35.0", false, false},
	{"golang.org/x/sync", "v0.20.0", false, false},
	// x/sys is direct since slice S10: internal/confine imports
	// golang.org/x/sys/unix. Same version, no new dependency (plan 4.7.9).
	{"golang.org/x/sys", "v0.41.0", true, false},
	{"golang.org/x/time", "v0.15.0", false, false},
	{"github.com/golang-jwt/jwt/v5", "v5.3.1", false, true},
	{"golang.org/x/tools", "v0.42.0", false, true},
}

// repoOwnModules are the modules that go.mod and go.sum held before S5a
// (their versions are governed by the deps policy and may change on their
// own; only the module set is pinned here). go-cmp is in go.sum only: the
// 'go mod tidy' of the intake adds its content hash (intake finding 2).
var repoOwnModules = []string{"go.yaml.in/yaml/v3", "google.golang.org/protobuf", "github.com/google/go-cmp"}

// sdkGoSum holds the two go.sum lines of the SDK itself. The h1 values
// equal the Go checksum database lookup recorded in the independent security reviewer's intake
// (ask 7); a different value means different code under the same version.
var sdkGoSum = []string{
	"github.com/modelcontextprotocol/go-sdk v1.9.1 h1:rNIV7/c0NLIZpknHmxmdQsl8APoJOUpH/L+vf0NChvI=",
	"github.com/modelcontextprotocol/go-sdk v1.9.1/go.mod h1:dL7u98E/zjJTGzEq+j30jQ8K2k1mb6LeAH4inEcSGts=",
}

// goSumLineCount is the number of lines of go.sum after S5a: 14 modules
// (11 of the intake plus yaml, protobuf and go-cmp) with two lines each.
// It is both the intake's tidy result (cea3e1cb...) and the count that the
// plan's decision D14 fixes.
const goSumLineCount = 28

// checkGoSum returns the problems of a go.sum text: a wrong line count, a
// module version outside the pinned set, a missing line, the wrong SDK
// hash. The module-set comparison is on module and version, so a changed
// version of the SDK or of any dependency of its closure is reported even
// when the line count stays 28.
func checkGoSum(data string) []string {
	var problems []string
	var lines []string
	sc := bufio.NewScanner(strings.NewReader(data))
	for sc.Scan() {
		if l := strings.TrimSpace(sc.Text()); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) != goSumLineCount {
		problems = append(problems, fmt.Sprintf("go.sum has %d lines, want %d", len(lines), goSumLineCount))
	}
	// versions maps module to the set of versions seen; hasContent and
	// hasMod record which of the two lines of each module version exist.
	type mv struct{ module, version string }
	hasContent, hasMod := map[mv]bool{}, map[mv]bool{}
	versions := map[string][]string{}
	for _, l := range lines {
		f := strings.Fields(l)
		if len(f) != 3 || !strings.HasPrefix(f[2], "h1:") {
			problems = append(problems, "malformed go.sum line: "+l)
			continue
		}
		v := strings.TrimSuffix(f[1], "/go.mod")
		key := mv{f[0], v}
		if strings.HasSuffix(f[1], "/go.mod") {
			hasMod[key] = true
		} else {
			hasContent[key] = true
		}
		if !slices.Contains(versions[f[0]], v) {
			versions[f[0]] = append(versions[f[0]], v)
		}
	}
	want := map[string]string{}
	for _, m := range sdkPinnedModules {
		want[m.module] = m.version
	}
	for _, m := range repoOwnModules {
		want[m] = "" // any single version
	}
	for module, vs := range versions {
		wv, ok := want[module]
		switch {
		case !ok:
			problems = append(problems, "go.sum has a module outside the intake list: "+module+" "+strings.Join(vs, ","))
		case len(vs) != 1:
			problems = append(problems, "go.sum has several versions of "+module+": "+strings.Join(vs, ","))
		case wv != "" && vs[0] != wv:
			problems = append(problems, "go.sum has "+module+" "+vs[0]+", the intake pins "+wv)
		}
	}
	for module := range want {
		if len(versions[module]) == 0 {
			problems = append(problems, "go.sum lacks the intake module "+module)
			continue
		}
		key := mv{module, versions[module][0]}
		if !hasContent[key] || !hasMod[key] {
			problems = append(problems, "go.sum lacks one of the two lines of "+module+" "+key.version)
		}
	}
	for _, l := range sdkGoSum {
		if !slices.Contains(lines, l) {
			problems = append(problems, "go.sum lacks the pinned SDK line: "+l)
		}
	}
	sort.Strings(problems)
	return problems
}

// checkGoMod returns the problems of a go.mod text: a replace, exclude,
// retract, godebug, tool or ignore directive; the SDK not required exactly
// once, at exactly v1.9.1, as a direct requirement; an indirect requirement
// outside the intake list or with another version; a module outside the
// intake that is not one of the repository's own. Versions of the
// repository's own modules are not pinned here.
func checkGoMod(data string) []string {
	var problems []string
	seen := map[string]string{}
	direct := map[string]bool{}
	inRequire := false
	sc := bufio.NewScanner(strings.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		code, comment, _ := strings.Cut(line, "//")
		code = strings.TrimSpace(code)
		indirect := strings.Contains(comment, "indirect")
		switch {
		case code == "":
		case code == "require (":
			inRequire = true
		case code == ")":
			inRequire = false
		case slices.Contains([]string{"replace", "exclude", "retract", "godebug", "tool", "ignore"}, strings.Fields(code)[0]):
			// The first word is compared whole: "toolchain" is a permitted
			// directive and must not match "tool".
			problems = append(problems, "go.mod has a forbidden directive: "+code)
		case inRequire || strings.HasPrefix(code, "require "):
			f := strings.Fields(strings.TrimPrefix(code, "require "))
			if len(f) != 2 {
				problems = append(problems, "malformed require line: "+code)
				continue
			}
			if prev, dup := seen[f[0]]; dup {
				problems = append(problems, "module required twice: "+f[0]+" "+prev+" and "+f[1])
			}
			seen[f[0]] = f[1]
			direct[f[0]] = !indirect
		}
	}
	for _, m := range sdkPinnedModules {
		v, ok := seen[m.module]
		switch {
		case m.goSumOnly:
			if ok {
				problems = append(problems, "go.mod requires "+m.module+", which the intake lists as go.sum-only")
			}
		case !ok:
			problems = append(problems, "go.mod lacks the intake requirement "+m.module)
		case v != m.version:
			problems = append(problems, "go.mod requires "+m.module+" "+v+", the intake pins "+m.version)
		case direct[m.module] != m.direct:
			problems = append(problems, fmt.Sprintf("go.mod requires %s with direct=%v, want %v", m.module, direct[m.module], m.direct))
		}
		delete(seen, m.module)
	}
	for module := range seen {
		if !slices.Contains(repoOwnModules, module) {
			problems = append(problems, "go.mod requires a module outside the intake list: "+module)
		}
	}
	sort.Strings(problems)
	return problems
}

// TestDependencyPins checks the real go.mod, go.sum and the absence of a
// vendor directory.
func TestDependencyPins(t *testing.T) {
	root := moduleRoot(t)
	mod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	sum, err := os.ReadFile(filepath.Join(root, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range checkGoMod(string(mod)) {
		t.Errorf("go.mod: %s", p)
	}
	for _, p := range checkGoSum(string(sum)) {
		t.Errorf("go.sum: %s", p)
	}
	if _, err := os.Stat(filepath.Join(root, "vendor")); err == nil {
		t.Error("a vendor directory exists; the intake forbids vendoring the SDK")
	}
}

// TestDependencyPinsTwins feeds the checkers a good file and then one
// planted deviation at a time, each of which must be reported.
func TestDependencyPinsTwins(t *testing.T) {
	root := moduleRoot(t)
	mod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	sum, err := os.ReadFile(filepath.Join(root, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	goodMod, goodSum := string(mod), string(sum)
	if p := checkGoMod(goodMod); len(p) != 0 {
		t.Fatalf("baseline go.mod has problems: %q", p)
	}
	if p := checkGoSum(goodSum); len(p) != 0 {
		t.Fatalf("baseline go.sum has problems: %q", p)
	}
	modTwins := []struct{ name, from, to, want string }{
		{"replace directive", "\nrequire (", "\nreplace " + sdkModule + " => ./sdk\n\nrequire (", "forbidden directive"},
		{"exclude directive", "\nrequire (", "\nexclude " + sdkModule + " v1.9.0\n\nrequire (", "forbidden directive"},
		{"SDK v1.9.0", sdkModule + " v1.9.1", sdkModule + " v1.9.0", "the intake pins v1.9.1"},
		{"SDK later version", sdkModule + " v1.9.1", sdkModule + " v1.9.2", "the intake pins v1.9.1"},
		{"SDK missing", "\t" + sdkModule + " v1.9.1\n", "", "lacks the intake requirement " + sdkModule},
		{"SDK made indirect", sdkModule + " v1.9.1", sdkModule + " v1.9.1 // indirect", "direct=false"},
		{"lookalike SDK path", sdkModule + " v1.9.1", "github.com/modelcontextprotocol-ce/go-sdk v1.9.1", "outside the intake list"},
		{"an indirect version bumped", "golang.org/x/oauth2 v0.35.0", "golang.org/x/oauth2 v0.36.0", "the intake pins v0.35.0"},
		{"an extra module", "\n)\n\nrequire (", "\n\texample.com/extra v1.0.0\n)\n\nrequire (", "outside the intake list: example.com/extra"},
	}
	for _, tw := range modTwins {
		t.Run("go.mod "+tw.name, func(t *testing.T) {
			if !strings.Contains(goodMod, tw.from) {
				t.Fatalf("twin precondition: %q not in go.mod", tw.from)
			}
			bad := strings.Replace(goodMod, tw.from, tw.to, 1)
			p := checkGoMod(bad)
			if !slices.ContainsFunc(p, func(s string) bool { return strings.Contains(s, tw.want) }) {
				t.Errorf("planted %q not reported (want substring %q): %q", tw.name, tw.want, p)
			}
		})
	}
	lines := strings.Split(strings.TrimSpace(goodSum), "\n")
	sumTwins := []struct {
		name string
		mut  func([]string) []string
		want string
	}{
		{"one line more", func(l []string) []string { return append(slices.Clone(l), "example.com/extra v1.0.0 h1:AAAA") }, "has 29 lines"},
		{"one line fewer", func(l []string) []string { return slices.Clone(l)[1:] }, "has 27 lines"},
		{"a module outside the list, same count", func(l []string) []string {
			c := slices.Clone(l)
			c[0] = "example.com/extra v1.0.0 h1:AAAA"
			return c
		}, "outside the intake list: example.com/extra"},
		{"SDK hash changed", func(l []string) []string {
			c := slices.Clone(l)
			for i := range c {
				if c[i] == sdkGoSum[0] {
					c[i] = strings.Replace(c[i], "h1:rNIV7", "h1:rNIV8", 1)
				}
			}
			return c
		}, "lacks the pinned SDK line"},
		{"a dependency version changed, same count", func(l []string) []string {
			c := slices.Clone(l)
			for i := range c {
				c[i] = strings.Replace(c[i], "golang.org/x/time v0.15.0", "golang.org/x/time v0.16.0", 1)
			}
			return c
		}, "the intake pins v0.15.0"},
		{"two versions of one module", func(l []string) []string {
			c := slices.Clone(l)
			c[0] = "github.com/golang-jwt/jwt/v5 v5.3.0 h1:AAAA"
			return c
		}, "several versions of github.com/golang-jwt/jwt/v5"},
	}
	for _, tw := range sumTwins {
		t.Run("go.sum "+tw.name, func(t *testing.T) {
			p := checkGoSum(strings.Join(tw.mut(lines), "\n") + "\n")
			if !slices.ContainsFunc(p, func(s string) bool { return strings.Contains(s, tw.want) }) {
				t.Errorf("planted %q not reported (want substring %q): %q", tw.name, tw.want, p)
			}
		})
	}
}
