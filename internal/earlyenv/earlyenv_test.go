// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package earlyenv

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/mcpserver"
)

const modulePathPrefix = "github.com/spinnaker-wind/canton-dx"

// moduleRoot walks up from the test directory to the directory with go.mod.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test directory")
		}
		dir = parent
	}
}

// goEnv is the hermetic environment of the go commands of this file: the
// caller's environment without the variables that change what is built or
// listed (and without MCPGODEBUG, so a stray value cannot disturb "go"),
// plus the settings that forbid downloads and toolchain switches.
func goEnv() []string {
	drop := map[string]bool{"GOOS": true, "GOARCH": true, "CGO_ENABLED": true, "GOFLAGS": true,
		"GOPROXY": true, "GOTOOLCHAIN": true, "GOWORK": true, "GOEXPERIMENT": true, Variable: true}
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if !drop[k] {
			env = append(env, kv)
		}
	}
	return append(env, "CGO_ENABLED=0", "GOFLAGS=-mod=readonly", "GOPROXY=off", "GOTOOLCHAIN=local", "GOWORK=off")
}

// TestShouldRefuse is the decision table of the pure function.
func TestShouldRefuse(t *testing.T) {
	set := func(v string) func(string) (string, bool) {
		return func(k string) (string, bool) { return v, k == Variable }
	}
	unset := func(string) (string, bool) { return "", false }
	cases := []struct {
		name   string
		args   []string
		lookup func(string) (string, bool)
		want   bool
	}{
		{"mcp, variable set", []string{"cdx", "mcp"}, set("x"), true},
		{"mcp with flags, variable set", []string{"cdx", "mcp", "--workspace", "/w"}, set("1"), true},
		{"mcp, variable set but empty", []string{"cdx", "mcp"}, set(""), true},
		{"mcp, variable well formed", []string{"cdx", "mcp"}, set("nointernalerrorcode=1"), true},
		{"mcp, variable unset", []string{"cdx", "mcp"}, unset, false},
		{"another command, variable set", []string{"cdx", "version"}, set("x"), false},
		{"help for mcp, variable set", []string{"cdx", "help", "mcp"}, set("x"), false},
		{"mcp is not the first argument", []string{"cdx", "--format", "mcp"}, set("x"), false},
		{"different case", []string{"cdx", "MCP"}, set("x"), false},
		{"trailing space", []string{"cdx", "mcp "}, set("x"), false},
		{"no arguments", []string{"cdx"}, set("x"), false},
		{"no program name", nil, set("x"), false},
		{"another variable only", []string{"cdx", "mcp"}, func(k string) (string, bool) { return "x", k == "GODEBUG" }, false},
	}
	for _, c := range cases {
		if got := shouldRefuse(c.args, c.lookup); got != c.want {
			t.Errorf("%s: shouldRefuse = %v, want %v", c.name, got, c.want)
		}
	}
}

// TestLineAndExitMatchTheVocabulary: the duplicated literals equal the
// single source of truth.
func TestLineAndExitMatchTheVocabulary(t *testing.T) {
	var v4 *mcpserver.Line
	for _, l := range mcpserver.Vocabulary() {
		if l.ID == "V4" {
			v4 = &l
		}
	}
	if v4 == nil || v4.Text != Line || v4.Exit != ExitCode || ExitCode != int(exitcode.InvalidInput) {
		t.Errorf("earlyenv line %q exit %d; vocabulary V4 %+v; exitcode.InvalidInput %d", Line, ExitCode, v4, exitcode.InvalidInput)
	}
	if Variable != "MCPGODEBUG" {
		t.Errorf("Variable = %q", Variable)
	}
}

// listed is the part of "go list -json" this file reads.
type listed struct {
	ImportPath string
	Imports    []string
}

// goListJSON runs "go list -json" (with -deps when deps is true) over the
// patterns from the module root and decodes every record.
func goListJSON(t *testing.T, deps bool, patterns ...string) []listed {
	t.Helper()
	args := []string{"list", "-json"}
	if deps {
		args = append(args, "-deps")
	}
	cmd := exec.Command("go", append(args, patterns...)...)
	cmd.Dir = moduleRoot(t)
	cmd.Env = goEnv()
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("go list: %v: %s", err, errb.String())
	}
	var pkgs []listed
	dec := json.NewDecoder(&out)
	for dec.More() {
		var p listed
		if err := dec.Decode(&p); err != nil {
			t.Fatal(err)
		}
		pkgs = append(pkgs, p)
	}
	return pkgs
}

// onlyOS reports whether imports is exactly ["os"].
func onlyOS(imports []string) bool { return slices.Equal(imports, []string{"os"}) }

// TestImportsOnlyOS pins the first fact of the package comment.
func TestImportsOnlyOS(t *testing.T) {
	pkgs := goListJSON(t, false, modulePathPrefix+"/internal/earlyenv")
	if len(pkgs) != 1 || !onlyOS(pkgs[0].Imports) {
		t.Errorf("internal/earlyenv must import exactly [os]; it imports %v", pkgs)
	}
	// The failing twin: the same predicate refuses an extra import.
	for _, bad := range [][]string{{"fmt", "os"}, {"os", "strings"}, {"os", modulePathPrefix + "/internal/exitcode"}, {}} {
		if onlyOS(bad) {
			t.Errorf("onlyOS accepted %v", bad)
		}
	}
}

// waitsForLater reports whether some import in imports sorts after path AND
// is not among already (the packages this package depends on, which are
// initialized before it can run). Such an import is still uninitialized when
// this package is picked, so the importing package cannot be ready yet. The
// second condition matters: "os" sorts after this package's path too, but it
// is a dependency of this package, so it proves nothing.
func waitsForLater(imports []string, path string, already map[string]bool) bool {
	return slices.ContainsFunc(imports, func(i string) bool { return i > path && !already[i] })
}

// TestSDKInitWaitsForALaterPackage pins the second fact of the package
// comment on the pinned SDK version.
func TestSDKInitWaitsForALaterPackage(t *testing.T) {
	const sdkInit = "github.com/modelcontextprotocol/go-sdk/internal/mcpgodebug"
	const ours = modulePathPrefix + "/internal/earlyenv"
	already := map[string]bool{}
	for _, p := range goListJSON(t, true, ours) {
		already[p.ImportPath] = true
	}
	var found *listed
	for _, p := range goListJSON(t, true, "./internal/earlyenv/testdata/probe") {
		if p.ImportPath == sdkInit {
			found = &p
		}
	}
	if found == nil {
		t.Fatalf("%s is not in the probe's closure", sdkInit)
	}
	if !waitsForLater(found.Imports, ours, already) {
		t.Errorf("%s imports %v: none sorts after %s and is outside its dependencies, so its init could run before the early refusal", sdkInit, found.Imports, ours)
	}
	// Failing twins: imports that all sort before ours, and imports that sort
	// after it but are dependencies of it (os).
	if waitsForLater([]string{"fmt", "bytes", "github.com/modelcontextprotocol/go-sdk/mcp"}, ours, already) {
		t.Error("waitsForLater accepted imports that all sort before the package")
	}
	if waitsForLater([]string{"fmt", "os"}, ours, already) {
		t.Error("waitsForLater accepted an import that is a dependency of the package")
	}
}

// buildProbe builds the fixture once per test and returns the binary path.
func buildProbe(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "probe")
	cmd := exec.Command("go", "build", "-o", bin, "./internal/earlyenv/testdata/probe")
	cmd.Dir = moduleRoot(t)
	cmd.Env = goEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build probe: %v: %s", err, out)
	}
	return bin
}

// runProbe runs the fixture with args and, when mcpgodebug is not nil, the
// variable set to *mcpgodebug. It returns stdout, stderr and the exit code.
func runProbe(t *testing.T, bin string, mcpgodebug *string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	if mcpgodebug != nil {
		cmd.Env = append(cmd.Env, Variable+"="+*mcpgodebug)
	}
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err := cmd.Run()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return so.String(), se.String(), code
}

// TestInitRunsBeforeTheSDK is the end-to-end proof on a real binary that
// links the SDK: for "mcp" every set value, malformed or not, gives the fixed
// line, exit 4 and nothing on stdout, and main is never reached. For another
// command the same malformed value used to panic in the SDK's own
// initialization (exit 2, a Go panic text); since independent security review S5c LOW-B it is
// removed before that, and main is reached.
func TestInitRunsBeforeTheSDK(t *testing.T) {
	bin := buildProbe(t)
	str := func(s string) *string { return &s }
	for _, v := range []string{"x", "1", "=", "a=b=c", ",", "key", "nointernalerrorcode=1", "badkey=1", ""} {
		so, se, code := runProbe(t, bin, str(v), "mcp", "--workspace", "/nonexistent")
		if so != "" || se != Line+"\n" || code != 4 {
			t.Errorf("mcp with MCPGODEBUG=%q: stdout %q stderr %q exit %d", v, so, se, code)
		}
	}
	// Variable unset: main is reached.
	if so, se, code := runProbe(t, bin, nil, "mcp"); so != "" || se != "MAIN reached\n" || code != 0 {
		t.Errorf("mcp, variable unset: stdout %q stderr %q exit %d", so, se, code)
	}
	// Another command with a malformed value: the variable is removed before
	// the SDK initializes, so main is reached and nothing panics (LOW-B).
	for _, v := range []string{"x", "1", "=", "a=b=c", ""} {
		so, se, code := runProbe(t, bin, str(v), "version")
		if so != "" || code != 0 || se != "MAIN reached\n" {
			t.Errorf("version with MCPGODEBUG=%q: stdout %q stderr %.80q exit %d", v, so, se, code)
		}
	}
	// No arguments at all, malformed value: main is reached too.
	if _, se, code := runProbe(t, bin, str("x")); se != "MAIN reached\n" || code != 0 {
		t.Errorf("no arguments with MCPGODEBUG=x: stderr %.80q exit %d", se, code)
	}
	// A well-formed value for another command is accepted.
	if _, se, code := runProbe(t, bin, str("nointernalerrorcode=1"), "version"); se != "MAIN reached\n" || code != 0 {
		t.Errorf("version with a well-formed value: stderr %q exit %d", se, code)
	}
}

// TestShouldDrop is the decision table of the LOW-B rule: every command but
// "mcp" drops a set MCPGODEBUG; "mcp" never does (it is refused instead).
func TestShouldDrop(t *testing.T) {
	set := func(v string) func(string) (string, bool) {
		return func(k string) (string, bool) { return v, k == Variable }
	}
	unset := func(string) (string, bool) { return "", false }
	cases := []struct {
		name   string
		args   []string
		lookup func(string) (string, bool)
		want   bool
	}{
		{"another command, variable set", []string{"cdx", "version"}, set("x"), true},
		{"another command, variable empty", []string{"cdx", "version"}, set(""), true},
		{"help for mcp, variable set", []string{"cdx", "help", "mcp"}, set("x"), true},
		{"no arguments, variable set", []string{"cdx"}, set("x"), true},
		{"different case is not mcp", []string{"cdx", "MCP"}, set("x"), true},
		{"another command, variable unset", []string{"cdx", "version"}, unset, false},
		{"mcp, variable set", []string{"cdx", "mcp"}, set("x"), false},
		{"mcp with flags, variable set", []string{"cdx", "mcp", "--workspace", "/w"}, set("x"), false},
		{"mcp, variable unset", []string{"cdx", "mcp"}, unset, false},
	}
	for _, c := range cases {
		if got := shouldDrop(c.args, c.lookup); got != c.want {
			t.Errorf("%s: shouldDrop = %v, want %v", c.name, got, c.want)
		}
		// The two rules never both apply.
		if shouldDrop(c.args, c.lookup) && shouldRefuse(c.args, c.lookup) {
			t.Errorf("%s: dropped and refused", c.name)
		}
	}
}
