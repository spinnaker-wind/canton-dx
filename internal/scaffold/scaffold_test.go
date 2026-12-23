// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scaffold

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// goldenName is the project name the golden files were written for.
const goldenName = "demo-app"

// parentHash digests every entry under dir (path, type, mode, content or
// link target), so two equal values mean a byte-identical tree.
func parentHash(t *testing.T, dir string) string {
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
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, _ := os.Readlink(p)
			h.Write([]byte(target))
		case info.Mode().IsRegular():
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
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

// TestValidateNameAccepts lists names the policy must accept.
func TestValidateNameAccepts(t *testing.T) {
	for _, name := range []string{"a", "demo", "demo-app", "c01-create-observers", "x1-y2", strings.Repeat("a", MaxNameLen)} {
		if err := ValidateName(name); err != nil {
			t.Errorf("ValidateName(%q) = %v, want nil", name, err)
		}
	}
}

// negativeNames is the M-3 negative name set (plus related cases). Each
// must be refused before anything is written.
var negativeNames = []string{
	"", ".", "..", "a/b", "/abs", "a\\b", "-x", "a b", " a", "a\t", strings.Repeat("a", MaxNameLen+1),
	"CON", "con", "nul", "com1", "lpt9", "daml", "daml-script", "Demo", "demo_app", "demo.app",
	"1demo", "demo-", "demo--app", "demo-1", "a\x00b", "a\x1b[31m", "a\nb", "dé", "../x", "x/..", "~",
}

func TestValidateNameRefuses(t *testing.T) {
	for _, name := range negativeNames {
		err := ValidateName(name)
		if !errors.Is(err, ErrInvalidName) {
			t.Errorf("ValidateName(%q) = %v, want ErrInvalidName", name, err)
			continue
		}
		if len(name) >= 4 && strings.Contains(err.Error(), name) {
			t.Errorf("ValidateName(%q): error repeats the name: %q", name, err)
		}
	}
}

// TestCreateNegativeLeavesParentIdentical: every refused name, an unknown
// template, and every kind of existing target leave the parent tree
// byte-identical.
func TestCreateNegativeLeavesParentIdentical(t *testing.T) {
	type tc struct {
		name, tmpl string
		setup      func(t *testing.T, parent string)
		want       error
	}
	var cases []tc
	for _, n := range negativeNames {
		cases = append(cases, tc{name: n, tmpl: "basic", want: ErrInvalidName})
	}
	cases = append(cases,
		tc{name: "demo", tmpl: "nope", want: ErrUnknownTemplate},
		tc{name: "demo", tmpl: "", want: ErrUnknownTemplate},
		tc{name: "demo", tmpl: "../basic", want: ErrUnknownTemplate},
		tc{name: "demo", tmpl: "basic", want: safeio.ErrExists, setup: func(t *testing.T, p string) {
			mustWrite(t, filepath.Join(p, "demo"), "a file")
		}},
		tc{name: "demo", tmpl: "multi-party", want: safeio.ErrExists, setup: func(t *testing.T, p string) {
			if err := os.Mkdir(filepath.Join(p, "demo"), 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		tc{name: "demo", tmpl: "basic", want: safeio.ErrExists, setup: func(t *testing.T, p string) {
			if err := os.Mkdir(filepath.Join(p, "real"), 0o700); err != nil {
				t.Fatal(err)
			}
			symlinkOrSkip(t, "real", filepath.Join(p, "demo"))
		}},
		tc{name: "demo", tmpl: "basic", want: safeio.ErrExists, setup: func(t *testing.T, p string) {
			symlinkOrSkip(t, "dangling-target", filepath.Join(p, "demo"))
		}},
		tc{name: "demo", tmpl: "basic", want: safeio.ErrExists, setup: func(t *testing.T, p string) {
			symlinkOrSkip(t, t.TempDir(), filepath.Join(p, "demo"))
		}},
	)
	for i, c := range cases {
		t.Run(strconv.Itoa(i)+"-"+strconv.Quote(c.name), func(t *testing.T) {
			parent := t.TempDir()
			mustWrite(t, filepath.Join(parent, "sibling.txt"), "keep")
			if c.setup != nil {
				c.setup(t, parent)
			}
			before := parentHash(t, parent)
			_, err := Create(parent, c.tmpl, c.name)
			if !errors.Is(err, c.want) {
				t.Fatalf("Create(%q, %q) = %v, want %v", c.tmpl, c.name, err, c.want)
			}
			if after := parentHash(t, parent); after != before {
				t.Errorf("parent tree changed")
			}
		})
	}
}

func mustWrite(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

// TestGoldenTrees creates both templates and compares the exact file
// list, the modes and the sha256 of every file with
// testdata/<template>.golden.txt. A change to a template must change its
// golden in the same commit.
func TestGoldenTrees(t *testing.T) {
	for _, tmpl := range Templates {
		t.Run(tmpl, func(t *testing.T) {
			parent := t.TempDir()
			paths, err := Create(parent, tmpl, goldenName)
			if err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(parent, goldenName)
			var got strings.Builder
			err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				info, err := os.Lstat(p)
				if err != nil {
					return err
				}
				rel, _ := filepath.Rel(root, p)
				rel = filepath.ToSlash(rel)
				if d.IsDir() {
					fmt.Fprintf(&got, "%04o dir %s\n", info.Mode().Perm(), rel)
					return nil
				}
				if !info.Mode().IsRegular() {
					t.Errorf("%s is not a regular file", rel)
				}
				b, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				sum := sha256.Sum256(b)
				fmt.Fprintf(&got, "%04o %s %s\n", info.Mode().Perm(), hex.EncodeToString(sum[:]), rel)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(filepath.Join("testdata", tmpl+".golden.txt"))
			if err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS != "windows" && got.String() != string(want) {
				t.Errorf("tree of %s =\n%s\nwant\n%s", tmpl, got.String(), want)
			}
			if len(paths) == 0 || paths[0] != ".gitignore" {
				t.Errorf("Create returned %q", paths)
			}
		})
	}
}

// TestNoLeftoverPlaceholders: no generated file holds a placeholder-shaped
// token, and every token in the embedded sources is a known placeholder.
func TestNoLeftoverPlaceholders(t *testing.T) {
	known := map[string]bool{PlaceholderName: true, PlaceholderSDK: true, PlaceholderTemplate: true}
	err := fs.WalkDir(templateFS, "templates", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, _ := templateFS.ReadFile(p)
		for _, tok := range placeholderPattern.FindAllString(string(b), -1) {
			if !known[tok] {
				t.Errorf("%s: unknown placeholder %s", p, tok)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tmpl := range Templates {
		files, err := Render(tmpl, goldenName)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if strings.Contains(string(f.Data), "__CDX_") || strings.Contains(string(f.Data), "{{") {
				t.Errorf("%s/%s keeps a placeholder", tmpl, f.Path)
			}
		}
	}
}

// TestLeftoverPlaceholderTwin is the failing twin of the check above: a
// text with an unknown token matches placeholderPattern.
func TestLeftoverPlaceholderTwin(t *testing.T) {
	if !placeholderPattern.MatchString("name: __CDX_PROJECT_NAM__") || !placeholderPattern.MatchString("__CDX_X__") {
		t.Fatal("placeholderPattern misses a leftover token")
	}
}

// TestSDKPinMatchesVersionsEnv: the generated daml.yaml pins exactly
// SDK_VERSION from tooling/versions.env (independent security review M-3 item 7).
func TestSDKPinMatchesVersionsEnv(t *testing.T) {
	f, err := os.Open("../../tooling/versions.env")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	want := ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "SDK_VERSION="); ok {
			want = v
		}
	}
	if want == "" {
		t.Fatal("SDK_VERSION not found in tooling/versions.env")
	}
	for _, tmpl := range Templates {
		files, err := Render(tmpl, goldenName)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, f := range files {
			if f.Path != "daml.yaml" {
				continue
			}
			for _, line := range strings.Split(string(f.Data), "\n") {
				if v, ok := strings.CutPrefix(line, "sdk-version: "); ok {
					found = true
					if v != want {
						t.Errorf("%s: sdk-version %q, versions.env SDK_VERSION %q", tmpl, v, want)
					}
				}
			}
		}
		if !found {
			t.Errorf("%s: daml.yaml has no sdk-version line", tmpl)
		}
	}
}

// TestScenariosParseStrict: every generated scenario parses with the
// strict YAMLLoader and passes the pre-boot checks of scenario.Validate
// (DAR existence is skipped: the DAR is a build output).
func TestScenariosParseStrict(t *testing.T) {
	for _, tmpl := range Templates {
		files, err := Render(tmpl, goldenName)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, f := range files {
			if !strings.HasSuffix(f.Path, ".scenario.yaml") {
				continue
			}
			n++
			doc, err := scenario.YAMLLoader{}.Parse(f.Data)
			if err != nil {
				t.Errorf("%s/%s: %v", tmpl, f.Path, err)
				continue
			}
			if doc.Name != goldenName {
				t.Errorf("%s: scenario name %q", tmpl, doc.Name)
			}
			if want := ".daml/dist/" + goldenName + "-0.0.1.dar"; len(doc.DARs) != 1 || doc.DARs[0] != want {
				t.Errorf("%s: dars %q, want %q", tmpl, doc.DARs, want)
			}
			d := *doc
			d.DARs = nil
			if err := scenario.Validate(d, ""); err != nil {
				t.Errorf("%s/%s: Validate: %v", tmpl, f.Path, err)
			}
		}
		if n != 1 {
			t.Errorf("%s: %d scenario files, want 1", tmpl, n)
		}
	}
}

// forbiddenImports are packages internal/scaffold must never import: no
// subprocess, and no template engine.
var forbiddenImports = []string{"os/exec", "text/template", "html/template", "syscall", "net", "net/http"}

// importViolations returns the forbidden imports of one Go source.
func importViolations(src string) ([]string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), "x.go", src, parser.ImportsOnly)
	if err != nil {
		return nil, err
	}
	var bad []string
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		for _, fb := range forbiddenImports {
			if p == fb {
				bad = append(bad, p)
			}
		}
	}
	return bad, nil
}

// TestImportGuard parses every Go file of this package (tests included)
// and refuses a forbidden import. TestImportGuardTwin proves the guard
// catches a planted one.
func TestImportGuard(t *testing.T) {
	matches, err := filepath.Glob("*.go")
	if err != nil || len(matches) == 0 {
		t.Fatalf("no Go files: %v", err)
	}
	for _, m := range matches {
		b, err := os.ReadFile(m)
		if err != nil {
			t.Fatal(err)
		}
		bad, err := importViolations(string(b))
		if err != nil {
			t.Fatal(err)
		}
		if len(bad) > 0 {
			t.Errorf("%s imports %q", m, bad)
		}
	}
}

func TestImportGuardTwin(t *testing.T) {
	for _, p := range forbiddenImports {
		bad, err := importViolations("package x\nimport _ \"" + p + "\"\n")
		if err != nil || len(bad) != 1 {
			t.Errorf("planted import %q not caught: %v %v", p, bad, err)
		}
	}
}
