// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpserver

// Shared plumbing of guards G1 and G2 (design note section 13): locating
// the module, running "go list" in a hermetic environment, and reading
// the committed allowlist files.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// guardPattern selects the guarded packages: every package whose import
// path starts with <module>/internal/mcp. A new mcp* package is guarded
// from its first commit.
const guardPattern = "./internal/mcp..."

// target is one GOOS/GOARCH pair of the five-target matrix of
// docs/distribution.md (design note section 13, leftover R3-10).
type target struct{ goos, goarch string }

// targets is the five-target matrix. linux/amd64 comes first: G2 and the
// twins run on it.
var targets = []target{
	{"linux", "amd64"}, {"linux", "arm64"}, {"darwin", "amd64"}, {"darwin", "arm64"}, {"windows", "amd64"},
}

// listPkg is the part of one "go list -json" record the guards read.
type listPkg struct {
	ImportPath     string
	Dir            string
	Standard       bool
	DepOnly        bool
	GoFiles        []string
	CgoFiles       []string
	SFiles         []string
	IgnoredGoFiles []string
	Imports        []string
	Export         string
	Error          *struct{ Err string }
	DepsErrors     []*struct{ Err string }
}

// listOpts selects one "go list" run.
type listOpts struct {
	// tgt is the GOOS/GOARCH pair.
	tgt target
	// cgo sets CGO_ENABLED=1 (the R3-1 list-only pass); otherwise 0.
	cgo bool
	// export adds -export, which compiles and reports export data (G2).
	export bool
	// overlay is the path of a -overlay JSON file, or "" for none. The
	// twins plant files through it, so the repository is never written.
	overlay string
}

// moduleRoot returns the directory holding go.mod, found by walking up
// from the test's working directory (the package directory). No path is
// hard-coded.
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

// modulePath returns the module path declared in go.mod.
func modulePath(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.TrimSpace(rest)
		}
	}
	t.Fatal("no module line in go.mod")
	return ""
}

// hermeticEnv returns the environment of a guard's "go list": the
// caller's environment without any variable that changes what is listed,
// plus the fixed settings that forbid downloads and toolchain switches.
func hermeticEnv(o listOpts) []string {
	drop := map[string]bool{"GOOS": true, "GOARCH": true, "CGO_ENABLED": true, "GOFLAGS": true,
		"GOPROXY": true, "GOTOOLCHAIN": true, "GOWORK": true, "GOEXPERIMENT": true}
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if !drop[k] {
			env = append(env, kv)
		}
	}
	cgo := "0"
	if o.cgo {
		cgo = "1"
	}
	return append(env, "GOOS="+o.tgt.goos, "GOARCH="+o.tgt.goarch, "CGO_ENABLED="+cgo,
		"GOFLAGS=-mod=readonly", "GOPROXY=off", "GOTOOLCHAIN=local", "GOWORK=off")
}

// goList runs "go list -deps -json" over patterns from the module root
// and decodes every record. Any package error, or a failing command, is
// returned as an error: the guards fail closed on anything they cannot
// list.
func goList(root string, o listOpts, patterns ...string) ([]listPkg, error) {
	args := []string{"list", "-deps", "-json"}
	if o.export {
		args = append(args, "-export")
	}
	if o.overlay != "" {
		args = append(args, "-overlay="+o.overlay)
	}
	cmd := exec.Command("go", append(args, patterns...)...)
	cmd.Dir = root
	cmd.Env = hermeticEnv(o)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("go list %s/%s cgo=%v: %v: %s", o.tgt.goos, o.tgt.goarch, o.cgo, err, stderr.String())
	}
	var pkgs []listPkg
	dec := json.NewDecoder(&stdout)
	for {
		var p listPkg
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, err
		}
		if p.Error != nil {
			return nil, fmt.Errorf("go list: %s: %s", p.ImportPath, p.Error.Err)
		}
		if len(p.DepsErrors) > 0 {
			return nil, fmt.Errorf("go list: %s: dependency error: %s", p.ImportPath, p.DepsErrors[0].Err)
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

// readLines returns the non-blank, non-comment lines of a committed
// allowlist file under testdata, each split into fields, and the sorted
// set of lines (fields joined by one space) for comparison.
func readLines(t *testing.T, name string) []string {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out = append(out, strings.Join(strings.Fields(line), " "))
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

// diffLines reports the lines only in want ("-", committed but no longer
// true) and only in got ("+", new and not yet reviewed).
func diffLines(want, got []string) []string {
	w, g := map[string]bool{}, map[string]bool{}
	for _, l := range want {
		w[l] = true
	}
	for _, l := range got {
		g[l] = true
	}
	var d []string
	for _, l := range want {
		if !g[l] {
			d = append(d, "- "+l)
		}
	}
	for _, l := range got {
		if !w[l] {
			d = append(d, "+ "+l)
		}
	}
	return d
}

// writeOverlay writes the planted files into a temporary directory and
// returns the path of a -overlay JSON file that maps each repository path
// (relative to root) to its planted content. Nothing in the repository is
// touched.
func writeOverlay(t *testing.T, root string, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	replace := map[string]string{}
	i := 0
	for rel, content := range files {
		i++
		src := filepath.Join(dir, fmt.Sprintf("planted%d", i))
		if err := os.WriteFile(src, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		replace[filepath.Join(root, filepath.FromSlash(rel))] = src
	}
	data, err := json.Marshal(map[string]any{"Replace": replace})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "overlay.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// overlayReader returns a file reader that honours an overlay: a path in
// the overlay's Replace map is read from its planted copy.
func overlayReader(t *testing.T, overlay string) func(string) ([]byte, error) {
	t.Helper()
	replace := map[string]string{}
	if overlay != "" {
		data, err := os.ReadFile(overlay)
		if err != nil {
			t.Fatal(err)
		}
		var o struct{ Replace map[string]string }
		if err := json.Unmarshal(data, &o); err != nil {
			t.Fatal(err)
		}
		replace = o.Replace
	}
	return func(path string) ([]byte, error) {
		if src, ok := replace[path]; ok {
			return os.ReadFile(src)
		}
		return os.ReadFile(path)
	}
}
