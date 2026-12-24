// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/claims"
)

// newTreeHash digests every entry under dir (path, mode, content or link
// target), so two equal values mean a byte-identical tree.
func newTreeHash(t *testing.T, dir string) string {
	t.Helper()
	h := sha256.New()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(h, "%s\x00%s\x00", filepath.ToSlash(rel), info.Mode())
		if info.Mode()&fs.ModeSymlink != 0 {
			target, _ := os.Readlink(p)
			h.Write([]byte(target))
		} else if info.Mode().IsRegular() {
			b, _ := os.ReadFile(p)
			h.Write(b)
		}
		h.Write([]byte{0})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// TestNewHelp: --help, -h and "cdx help new" print the golden help, and
// top-level help lists the command.
func TestNewHelp(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("testdata", "new-help.stdout.txt"))
	if err != nil {
		t.Fatal(err)
	}
	wantText := strings.ReplaceAll(string(want), "@SCOPE@", claims.Scope)
	for _, args := range [][]string{{"new", "--help"}, {"new", "-h"}, {"help", "new"}, {"new", "x", "--help"}} {
		var out, errb bytes.Buffer
		if code := run(args, &out, &errb); code != 0 || out.String() != wantText || errb.Len() != 0 {
			t.Errorf("run(%q) = %d\n%s\nstderr %q", args, code, out.String(), errb.String())
		}
	}
	if !strings.Contains(usageText(), "  new       ") {
		t.Errorf("top-level help does not list new")
	}
}

// TestNewCreates: both templates, with and without --no-git, create the
// project in the given directory and print the file list; --no-git
// changes nothing (byte-identical tree and output).
func TestNewCreates(t *testing.T) {
	for _, tc := range []struct {
		args []string
		tmpl string
	}{
		{[]string{"demo"}, "basic"},
		{[]string{"--template", "basic", "demo"}, "basic"},
		{[]string{"--template", "multi-party", "demo"}, "multi-party"},
		{[]string{"demo", "--template=multi-party"}, "multi-party"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			plain, withGit := t.TempDir(), t.TempDir()
			var out, errb bytes.Buffer
			if code := runNew(plain, tc.args, &out, &errb); code != 0 || errb.Len() != 0 {
				t.Fatalf("exit %d, stderr %q", code, errb.String())
			}
			if !strings.HasPrefix(out.String(), "Created demo/ from template \""+tc.tmpl+"\":\n") ||
				!strings.Contains(out.String(), "  demo/scenarios/main.scenario.yaml\n") ||
				!strings.HasSuffix(out.String(), "cdx test scenarios/main.scenario.yaml\n") {
				t.Errorf("stdout =\n%s", out.String())
			}
			var out2 bytes.Buffer
			if code := runNew(withGit, append([]string{"--no-git"}, tc.args...), &out2, &errb); code != 0 {
				t.Fatalf("--no-git exit %d", code)
			}
			if newTreeHash(t, plain) != newTreeHash(t, withGit) || out.String() != out2.String() {
				t.Errorf("--no-git changed the result")
			}
			if _, err := os.Lstat(filepath.Join(plain, "demo", ".git")); !os.IsNotExist(err) {
				t.Errorf(".git exists: %v", err)
			}
		})
	}
}

// TestNewInvalidInput: every M-3 negative case exits 4, writes nothing to
// stdout, prints the scope sentence, and leaves the parent byte-identical.
func TestNewInvalidInput(t *testing.T) {
	type tc struct {
		args  []string
		setup func(t *testing.T, dir string)
		msg   string
	}
	cases := []tc{
		{args: []string{}, msg: "cdx: new: no project name given."},
		{args: []string{"a", "b"}, msg: `cdx: new: unexpected argument "b"; give one project name.`},
		{args: []string{"--bogus", "a"}, msg: `cdx: new: unknown option "--bogus".`},
		{args: []string{"a", "--template"}, msg: `cdx: new: option "--template" needs a value (basic or multi-party).`},
		{args: []string{"--template", "nope", "a"}, msg: "cdx: new: unknown --template \"nope\" (want basic or multi-party).\n" + newHint},
		{args: []string{"--template", "basik", "a"}, msg: `Did you mean "basic"?`},
		{args: []string{"--template", "", "a"}, msg: `unknown --template ""`},
		{args: []string{"--template", "../basic", "a"}, msg: "unknown --template"},
	}
	for _, n := range []string{"", ".", "..", "a/b", "/abs", "-x", "a b", strings.Repeat("a", 65), "CON", "con", "Demo", "demo_app", "1demo", "demo-", "a\x00b", "a\x1b[2J", "../x", "dé"} {
		cases = append(cases, tc{args: []string{"--", n}, msg: "cdx: new: invalid project name "})
	}
	exists := "already exists in this directory"
	cases = append(cases,
		tc{args: []string{"demo"}, msg: exists, setup: func(t *testing.T, d string) {
			if err := os.WriteFile(filepath.Join(d, "demo"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		tc{args: []string{"demo"}, msg: exists, setup: func(t *testing.T, d string) {
			if err := os.Mkdir(filepath.Join(d, "demo"), 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		tc{args: []string{"demo"}, msg: exists, setup: func(t *testing.T, d string) {
			if err := os.Mkdir(filepath.Join(d, "real"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("real", filepath.Join(d, "demo")); err != nil {
				t.Skip(err)
			}
		}},
		tc{args: []string{"demo"}, msg: exists, setup: func(t *testing.T, d string) {
			if err := os.Symlink("nowhere", filepath.Join(d, "demo")); err != nil {
				t.Skip(err)
			}
		}},
	)
	for i, c := range cases {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "sibling.txt"), []byte("keep"), 0o600); err != nil {
				t.Fatal(err)
			}
			if c.setup != nil {
				c.setup(t, dir)
			}
			before := newTreeHash(t, dir)
			var out, errb bytes.Buffer
			code := runNew(dir, c.args, &out, &errb)
			if code != 4 || out.Len() != 0 {
				t.Errorf("runNew(%q) = %d, stdout %q", c.args, code, out.String())
			}
			if !strings.Contains(errb.String(), c.msg) || strings.Contains(errb.String(), claims.Scope) {
				t.Errorf("runNew(%q) stderr = %q, want %q", c.args, errb.String(), c.msg)
			}
			if strings.ContainsAny(errb.String(), "\x00\x1b") {
				t.Errorf("stderr carries a control character: %q", errb.String())
			}
			if newTreeHash(t, dir) != before {
				t.Errorf("runNew(%q) changed the parent directory", c.args)
			}
		})
	}
}

// TestNewUnwritableParent: a directory the process cannot write is an
// environment error (exit 2) and nothing is left behind.
func TestNewUnwritableParent(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	var out, errb bytes.Buffer
	if code := runNew(dir, []string{"demo"}, &out, &errb); code != 2 || out.Len() != 0 {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out.String(), errb.String())
	}
	if !strings.Contains(errb.String(), `cdx: new: cannot create "demo"`) {
		t.Errorf("stderr = %q", errb.String())
	}
}

// TestNewRunsFromWorkingDirectory: "cdx new" through run() writes into
// the process working directory.
func TestNewRunsFromWorkingDirectory(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	var out, errb bytes.Buffer
	if code := run([]string{"new", "wd-demo"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "wd-demo", "daml.yaml")); err != nil {
		t.Error(err)
	}
}

// TestNewImportGuard: newcmd.go imports no subprocess or template
// package, so cdx new cannot spawn git or anything else. The planted
// twin proves the check catches such an import.
func TestNewImportGuard(t *testing.T) {
	check := func(src string) []string {
		f, err := parser.ParseFile(token.NewFileSet(), "x.go", src, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		var bad []string
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			switch p {
			case "os/exec", "text/template", "html/template", "syscall":
				bad = append(bad, p)
			}
		}
		return bad
	}
	src, err := os.ReadFile("newcmd.go")
	if err != nil {
		t.Fatal(err)
	}
	if bad := check(string(src)); len(bad) > 0 {
		t.Errorf("newcmd.go imports %q", bad)
	}
	if bad := check("package main\nimport \"os/exec\"\n"); len(bad) != 1 {
		t.Errorf("planted os/exec import not caught")
	}
}
