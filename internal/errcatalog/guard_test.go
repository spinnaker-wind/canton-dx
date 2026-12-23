// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package errcatalog

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// forbiddenImports are the packages internal/errcatalog must never import
// (M-4 item 1): no network, no process, no system call, no template
// engine, and neither the ledger client nor the sandbox backend. The
// catalog is a pure read-only lookup.
var forbiddenImports = []string{
	"net", "net/http", "os/exec", "syscall", "text/template", "html/template",
	"github.com/spinnaker-wind/canton-dx/internal/ledger",
	"github.com/spinnaker-wind/canton-dx/internal/backend",
}

// importViolations returns the forbidden imports of one Go source text.
func importViolations(src string) ([]string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), "x.go", src, parser.ImportsOnly)
	if err != nil {
		return nil, err
	}
	var bad []string
	for _, imp := range f.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			return nil, err
		}
		for _, fb := range forbiddenImports {
			if p == fb {
				bad = append(bad, p)
			}
		}
	}
	return bad, nil
}

// TestImportGuard parses every Go file of this package, tests included,
// and refuses a forbidden import. TestImportGuardTwin proves the guard
// catches a planted one.
func TestImportGuard(t *testing.T) {
	matches, err := filepath.Glob("*.go")
	if err != nil || len(matches) < 6 {
		t.Fatalf("expected the package's Go files, got %v (%v)", matches, err)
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

// TestImportGuardTwin is the failing twin: a source that imports each
// forbidden package, in the plain, aliased and blank forms, must be
// reported, and a clean source must not.
func TestImportGuardTwin(t *testing.T) {
	for _, p := range forbiddenImports {
		for _, form := range []string{"import _ \"" + p + "\"\n", "import x \"" + p + "\"\n", "import \"" + p + "\"\n", "import (\n\t\"strings\"\n\t\"" + p + "\"\n)\n"} {
			bad, err := importViolations("package x\n" + form)
			if err != nil || len(bad) != 1 || bad[0] != p {
				t.Errorf("planted import %q (%q) not caught: %v %v", p, form, bad, err)
			}
		}
	}
	if bad, err := importViolations("package x\nimport \"strings\"\nimport \"net/url\"\n"); err != nil || len(bad) != 0 {
		t.Errorf("clean source reported: %v %v", bad, err)
	}
}
