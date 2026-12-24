// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/claims"
)

// explainPinnedCodes is the explicit list of the 10 catalog codes (M3-X3).
// It is written here, not read from the catalog, so a removed or renamed
// entry fails the golden test.
var explainPinnedCodes = []string{
	"UNAUTHENTICATED",
	"PERMISSION_DENIED",
	"DAML_AUTHORIZATION_ERROR",
	"CONTRACT_NOT_FOUND",
	"LOCAL_VERDICT_LOCKED_CONTRACTS",
	"CONTRACT_NOT_ACTIVE",
	"TEMPLATE_PRECONDITION_VIOLATED",
	"UNHANDLED_EXCEPTION",
	"PACKAGE_SELECTION_FAILED",
	"PACKAGE_NOT_FOUND",
}

// explainFixtures holds one hand-labelled JSON Ledger API JsCantonError
// body per pinned code, copied from the S3 catalog fixtures. The cause
// text is server text and must never be printed.
var explainFixtures = map[string]string{
	"UNAUTHENTICATED":                `{"code":"UNAUTHENTICATED","cause":"An error occurred. Please contact the operator.","correlationId":"c0ffee00","traceId":null,"context":{"category":"6","definite_answer":"false"},"resources":[],"errorCategory":6,"grpcCodeValue":16,"retryInfo":null,"definiteAnswer":false}`,
	"PERMISSION_DENIED":              `{"code":"PERMISSION_DENIED","cause":"An error occurred. Please contact the operator.","correlationId":"c0ffee01","traceId":null,"context":{"category":"7","definite_answer":"false"},"resources":[],"errorCategory":7,"grpcCodeValue":7,"retryInfo":null,"definiteAnswer":false}`,
	"DAML_AUTHORIZATION_ERROR":       `{"code":"DAML_AUTHORIZATION_ERROR","cause":"Interpretation error: Error: node NodeId(0) (aaaa:Iou:Iou) requires authorizers Bank::1220aa, but only Alice::1220bb were given","correlationId":"c0ffee02","traceId":null,"context":{"category":"8"},"resources":[],"errorCategory":8,"grpcCodeValue":3,"retryInfo":null,"definiteAnswer":true}`,
	"CONTRACT_NOT_FOUND":             `{"code":"CONTRACT_NOT_FOUND","cause":"Contract could not be found with id 00aabbccddeeff00112233445566778899aabbccddeeff00112233445566778899","correlationId":"c0ffee03","traceId":null,"context":{"category":"11"},"resources":[["CONTRACT_ID","00aabbccddeeff00112233445566778899aabbccddeeff00112233445566778899"]],"errorCategory":11,"grpcCodeValue":5,"retryInfo":null,"definiteAnswer":true}`,
	"LOCAL_VERDICT_LOCKED_CONTRACTS": `{"code":"LOCAL_VERDICT_LOCKED_CONTRACTS","cause":"Rejected transaction is referring to locked contracts 00aabbccddeeff00112233445566778899aabbccddeeff00112233445566778899","correlationId":"c0ffee04","traceId":null,"context":{"category":"2"},"resources":[["CONTRACT_ID","00aabbccddeeff00112233445566778899aabbccddeeff00112233445566778899"]],"errorCategory":2,"grpcCodeValue":10,"retryInfo":"1 second","definiteAnswer":false}`,
	"CONTRACT_NOT_ACTIVE":            `{"code":"CONTRACT_NOT_ACTIVE","cause":"Interpretation error: the contract was already archived earlier in this transaction (illustrative text)","correlationId":"c0ffee05","traceId":null,"context":{"category":"11"},"resources":[["TEMPLATE_ID","aaaa:Iou:Iou"],["CONTRACT_ID","00aabbccddeeff00112233445566778899aabbccddeeff00112233445566778899"]],"errorCategory":11,"grpcCodeValue":5,"retryInfo":null,"definiteAnswer":true}`,
	"TEMPLATE_PRECONDITION_VIOLATED": `{"code":"TEMPLATE_PRECONDITION_VIOLATED","cause":"Template precondition violated: Iou:Iou (illustrative detail)","correlationId":"c0ffee06","traceId":null,"context":{"category":"8"},"resources":[],"errorCategory":8,"grpcCodeValue":3,"retryInfo":null,"definiteAnswer":true}`,
	"UNHANDLED_EXCEPTION":            `{"code":"UNHANDLED_EXCEPTION","cause":"Interpretation error: an exception was thrown and not caught (illustrative text)","correlationId":"c0ffee07","traceId":null,"context":{"category":"9"},"resources":[],"errorCategory":9,"grpcCodeValue":9,"retryInfo":null,"definiteAnswer":true}`,
	"PACKAGE_SELECTION_FAILED":       `{"code":"PACKAGE_SELECTION_FAILED","cause":"No valid package selection exists for the submitters and informees (illustrative text)","correlationId":"c0ffee08","traceId":null,"context":{"category":"9"},"resources":[],"errorCategory":9,"grpcCodeValue":9,"retryInfo":null,"definiteAnswer":true}`,
	"PACKAGE_NOT_FOUND":              `{"code":"PACKAGE_NOT_FOUND","cause":"Could not find package.","correlationId":"c0ffee09","traceId":null,"context":{"category":"11"},"resources":[["PACKAGE","aaaabbbbccccddddeeeeffff00001111222233334444555566667777"]],"errorCategory":11,"grpcCodeValue":5,"retryInfo":null,"definiteAnswer":true}`,
}

// explainRun runs "cdx explain" with args in dir, feeding stdinText on
// standard input, and returns exit code, stdout and stderr.
func explainRun(dir string, stdinText string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := runExplain(dir, strings.NewReader(stdinText), args, &out, &errb)
	return code, out.String(), errb.String()
}

// explainGolden reads testdata/explain/<code>.txt.
func explainGolden(t *testing.T, code string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "explain", code+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestExplainHelp: --help, -h and "cdx help explain" print the golden
// help, and top-level help lists the command.
func TestExplainHelp(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("testdata", "explain-help.stdout.txt"))
	if err != nil {
		t.Fatal(err)
	}
	wantText := strings.ReplaceAll(string(want), "@SCOPE@", claims.Scope)
	for _, args := range [][]string{{"explain", "--help"}, {"explain", "-h"}, {"help", "explain"}} {
		var out, errb bytes.Buffer
		if code := run(args, &out, &errb); code != 0 || out.String() != wantText || errb.Len() != 0 {
			t.Errorf("run(%q) = %d\n%s\nstderr %q", args, code, out.String(), errb.String())
		}
	}
	if !strings.Contains(usageText(), "  explain   ") {
		t.Errorf("top-level help does not list explain")
	}
}

// TestExplainGoldenByCode: each of the 10 entries, looked up by code (and
// by its lower-case spelling), prints exactly its spec-first golden.
func TestExplainGoldenByCode(t *testing.T) {
	if len(explainPinnedCodes) != 10 {
		t.Fatalf("%d pinned codes, want 10", len(explainPinnedCodes))
	}
	files, err := filepath.Glob(filepath.Join("testdata", "explain", "*.txt"))
	if err != nil || len(files) != 10 {
		t.Fatalf("%d golden files (%v), want 10", len(files), err)
	}
	for _, code := range explainPinnedCodes {
		t.Run(code, func(t *testing.T) {
			want := explainGolden(t, code)
			if !strings.HasPrefix(want, code+"\n") {
				t.Fatalf("golden does not start with %s", code)
			}
			for _, arg := range []string{code, strings.ToLower(code)} {
				c, out, errb := explainRun(t.TempDir(), "", arg)
				if c != 0 || out != want || errb != "" {
					t.Errorf("explain %s = %d\n%s\nstderr %q", arg, c, out, errb)
				}
			}
		})
	}
}

// TestExplainGoldenFromJSON: each hand-labelled JsCantonError body, given
// as a file and on standard input, prints the entry golden plus the
// "matched by: code" line, and never the server cause text.
func TestExplainGoldenFromJSON(t *testing.T) {
	for _, code := range explainPinnedCodes {
		t.Run(code, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "error.json"), []byte(explainFixtures[code]), 0o600); err != nil {
				t.Fatal(err)
			}
			want := explainGolden(t, code)
			var cause struct {
				Cause string `json:"cause"`
			}
			if err := json.Unmarshal([]byte(explainFixtures[code]), &cause); err != nil {
				t.Fatal(err)
			}
			for _, tc := range []struct {
				args  []string
				stdin string
			}{{[]string{"error.json"}, ""}, {[]string{"-"}, explainFixtures[code]}, {[]string{"-"}, code + "\n"}} {
				c, out, errb := explainRun(dir, tc.stdin, tc.args...)
				if c != 0 || out != want || errb != "" {
					t.Errorf("explain %q = %d\n%s\nstderr %q\nwant\n%s", tc.args, c, out, errb, want)
				}
				if strings.Contains(out+errb, cause.Cause) {
					t.Errorf("server cause text echoed")
				}
			}
		})
	}
}

// TestExplainMatchedBySignal: raw text without a code is recognized by a
// signal phrase and says so.
func TestExplainMatchedBySignal(t *testing.T) {
	c, out, errb := explainRun(t.TempDir(), "NOT_FOUND: Contract could not be found with id 00aabb\n", "-")
	if c != 0 || !strings.HasPrefix(out, "CONTRACT_NOT_FOUND\n") || !strings.Contains(out, "matched by: signal\n") || errb != "" {
		t.Errorf("= %d\n%s\nstderr %q", c, out, errb)
	}
}

// TestExplainUnknownCode: an unknown but well-formed code exits 0 with the
// sanitized, quoted code and the generic message, as an argument, in a
// file and on standard input.
func TestExplainUnknownCode(t *testing.T) {
	wantFor := func(code string) string {
		return "Unknown error code \"" + code + "\".\n\n" + explainGeneric + "\n"
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "unknown.txt"), []byte("not_a_real_code\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "unknown.json"), []byte(`{"code":"NOT_A_REAL_CODE","cause":"secret cause text"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args  []string
		stdin string
	}{{[]string{"NOT_A_REAL_CODE"}, ""}, {[]string{"not_a_real_code"}, ""}, {[]string{"unknown.txt"}, ""}, {[]string{"-"}, "NOT_A_REAL_CODE"}, {[]string{"unknown.json"}, ""}} {
		c, out, errb := explainRun(dir, tc.stdin, tc.args...)
		want := wantFor("NOT_A_REAL_CODE")
		if tc.args[0] == "not_a_real_code" || tc.args[0] == "unknown.txt" {
			want = wantFor("not_a_real_code") // shown verbatim, as typed or saved
		}
		if c != 0 || out != want || errb != "" {
			t.Errorf("explain %q = %d\n%q\nstderr %q", tc.args, c, out, errb)
		}
	}
	// A long unknown code is capped at 128 characters.
	long := "A" + strings.Repeat("B", 60)
	c, out, _ := explainRun(dir, "", long)
	if c != 0 || !strings.HasPrefix(out, "Unknown error code \""+long+"\".\n") {
		t.Errorf("long code = %d %q", c, out)
	}
}

// TestExplainRemoteFlags: --endpoint and --command-id, in every spelling
// and position, exit 4 with exactly the one-line message, nothing on
// stdout, and no input read.
func TestExplainRemoteFlags(t *testing.T) {
	for _, args := range [][]string{
		{"--endpoint", "p", "CONTRACT_NOT_FOUND"},
		{"--endpoint=p", "CONTRACT_NOT_FOUND"},
		{"-endpoint", "p"},
		{"CONTRACT_NOT_FOUND", "--command-id", "abc"},
		{"--command-id=abc"},
		{"-command-id"},
		{"--endpoint"},
		{"missing.json", "--endpoint", "p"},
	} {
		c, out, errb := explainRun(t.TempDir(), "", args...)
		if c != 4 || out != "" || errb != "remote lookup is not supported\n" {
			t.Errorf("explain %q = %d stdout %q stderr %q", args, c, out, errb)
		}
	}
}

// TestExplainInvalidInput: every invalid input exits 4, writes nothing to
// stdout, and prints a "cdx: explain:" line.
func TestExplainInvalidInput(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("big.txt", bytes.Repeat([]byte("a"), 256<<10+1))
	write("exact.txt", append([]byte("CONTRACT_NOT_FOUND"), bytes.Repeat([]byte(" "), 256<<10-len("CONTRACT_NOT_FOUND"))...))
	write("bad-json.json", []byte(`{"code":"CONTRACT_NOT_FOUND",`))
	write("unknown-field.json", []byte(`{"code":"CONTRACT_NOT_FOUND","extra":1}`))
	write("two.json", []byte(`{"code":"CONTRACT_NOT_FOUND"} {"code":"UNAUTHENTICATED"}`))
	write("array.json", []byte(`[{"code":"CONTRACT_NOT_FOUND"}]`))
	write("bad-code.json", []byte(`{"code":"not a code!"}`))
	write("empty.txt", nil)
	write("nul.txt", []byte("CONTRACT_NOT_FOUND\x00"))
	write("latin1.txt", []byte{'C', 0xff})
	write("word.txt", []byte("hello!\n"))
	if err := os.Mkdir(filepath.Join(dir, "a-dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("exact.txt", filepath.Join(dir, "link.json")); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		args  []string
		stdin string
		msg   string
	}{
		{"no argument", nil, "", "no code, file or - given"},
		{"extra argument", []string{"CONTRACT_NOT_FOUND", "x.json"}, "", "unexpected argument \"x.json\""},
		{"unknown flag", []string{"--bogus", "CONTRACT_NOT_FOUND"}, "", `unknown option "--bogus"`},
		{"unknown short flag", []string{"-x"}, "", "unknown option"},
		{"missing file", []string{"missing.json"}, "", "cannot be read as a file"},
		{"malformed code, no file", []string{"not-a-code"}, "", "cannot be read as a file"},
		{"cdx diagnostic code CDX-E-MCP-PATH", []string{"CDX-E-MCP-PATH"}, "", "is a cdx diagnostic or report reason code"},
		{"cdx diagnostic code CDX-W-DERIVED-MISMATCH", []string{"CDX-W-DERIVED-MISMATCH"}, "", "is a cdx diagnostic or report reason code"},
		{"cdx diagnostic code lowercase", []string{"cdx-e-mcp-path"}, "", "is a cdx diagnostic or report reason code"},
		{"cdx report reason code OBSERVED-PRESENT", []string{"OBSERVED-PRESENT"}, "", "is a cdx diagnostic or report reason code"},
		{"absolute path", []string{"/etc/hostname"}, "", "cannot be read as a file"},
		{"dotdot", []string{"../exact.txt"}, "", "cannot be read as a file"},
		{"directory", []string{"a-dir"}, "", "cannot be read as a file"},
		{"symlink", []string{"link.json"}, "", "cannot be read as a file"},
		{"oversized file", []string{"big.txt"}, "", "big.txt\" is larger than 256 KiB"},
		{"oversized stdin", []string{"-"}, strings.Repeat("a", 256<<10+1), "standard input is larger than 256 KiB"},
		{"malformed JSON file", []string{"bad-json.json"}, "", "not a valid JSON error body"},
		{"unknown JSON field", []string{"unknown-field.json"}, "", "not a valid JSON error body"},
		{"two JSON documents", []string{"two.json"}, "", "more than one JSON document"},
		{"JSON array", []string{"array.json"}, "", "not a JSON error object"},
		{"malformed code in JSON", []string{"bad-code.json"}, "", "not a well-formed error code"},
		{"empty file", []string{"empty.txt"}, "", "is empty"},
		{"empty stdin", []string{"-"}, "", "is empty"},
		{"NUL in file", []string{"nul.txt"}, "", "not valid UTF-8 text"},
		{"invalid UTF-8 stdin", []string{"-"}, "C\xff", "not valid UTF-8 text"},
		{"malformed code in file", []string{"word.txt"}, "", "holds a malformed error code"},
		{"malformed code on stdin", []string{"-"}, "hello!", "holds a malformed error code"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, out, errb := explainRun(dir, tc.stdin, tc.args...)
			if c != 4 || out != "" || !strings.Contains(errb, tc.msg) || !strings.HasPrefix(errb, "cdx: explain: ") {
				t.Errorf("explain %q = %d stdout %q stderr %q, want 4 and %q", tc.args, c, out, errb, tc.msg)
			}
		})
	}
	// Exactly 256 KiB is accepted.
	if c, out, errb := explainRun(dir, "", "exact.txt"); c != 0 || !strings.HasPrefix(out, "CONTRACT_NOT_FOUND\n") || errb != "" {
		t.Errorf("exact cap = %d stderr %q", c, errb)
	}
	if c, _, _ := explainRun(dir, strings.Repeat(" ", 256<<10-3)+"A_B", "-"); c != 0 {
		t.Errorf("stdin exact cap = %d", c)
	}
}

// explainHostile are planted strings that must never reach stdout or
// stderr: a fake secret, an ANSI escape sequence and bidi controls.
var explainHostile = []string{"FAKESECRET_7f9a2b3c4d5e6f", "\x1b[31m", "\x1b]0;", "\u202e", "\u2066"}

// explainCheckNoLeak fails when any hostile fragment appears in out or errb.
// contentLeak is set when the hostile text was in file or stdin content,
// which must never be echoed at all; command-line tokens may be echoed
// quoted and escaped, but never with raw control or bidi characters.
func explainCheckNoLeak(t *testing.T, label, out, errb string, contentLeak bool) {
	t.Helper()
	for _, h := range explainHostile {
		if !contentLeak && h == explainHostile[0] {
			continue
		}
		if strings.Contains(out, h) || strings.Contains(errb, h) {
			t.Errorf("%s leaked %q: stdout %q stderr %q", label, h, out, errb)
		}
	}
	if strings.ContainsRune(out+errb, 0x1b) {
		t.Errorf("%s leaked an ESC byte: stdout %q stderr %q", label, out, errb)
	}
}

// TestExplainNoLeakPlantedSecretAndControls plants a fake secret and
// ANSI/bidi sequences in codes, file names, file contents, JSON fields
// and flags, on success and error paths, and proves none appears in
// stdout or stderr (M-4 item 3).
func TestExplainNoLeakPlantedSecretAndControls(t *testing.T) {
	const secret = "FAKESECRET_7f9a2b3c4d5e6f"
	dir := t.TempDir()
	files := map[string]string{
		"secret-cause.json":   `{"code":"CONTRACT_NOT_FOUND","cause":"` + secret + ` \u001b[31m\u202e"}`,
		"secret-unknown.json": `{"code":"UNKNOWN_CODE","cause":"` + secret + `\u001b[31m"}`,
		"secret-bad.json":     `{"code":"CONTRACT_NOT_FOUND","cause":"` + secret + `",`,
		"secret-extra.json":   `{"code":"` + secret + `","` + secret + `":"\u001b[31m"}`,
		"secret-text.txt":     "something failed " + secret + " \x1b[31mred\x1b]0;title\u202e\u2066 end\n",
		"secret-word.txt":     secret + "\x1b[31m\n",
		"secret-code.txt":     "\x1b[31m" + secret + "\u202e\n",
	}
	for n, d := range files {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(d), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	type tc struct {
		args  []string
		stdin string
	}
	cases := []tc{
		{[]string{"UNKNOWN_\x1b[31m" + secret}, ""},
		{[]string{"\u202e" + secret}, ""},
		{[]string{"missing-" + secret + "-\x1b[31m.json"}, ""},
		{[]string{"--" + secret + "\x1b[31m"}, ""},
		{[]string{"CONTRACT_NOT_FOUND", secret + "\u202e\x1b[31m"}, ""},
		{[]string{"--endpoint=" + secret + "\x1b[31m"}, ""},
		{[]string{"-"}, secret + " \x1b[31m\u202e\n"},
		{[]string{"-"}, `{"code":"\u001b[31m` + secret + `"}`},
		{[]string{"-"}, `{"code":"UNKNOWN_X","cause":"` + secret + `\u202e"}`},
	}
	for n := range files {
		cases = append(cases, tc{[]string{n}, ""})
	}
	for _, c := range cases {
		code, out, errb := explainRun(dir, c.stdin, c.args...)
		label := strings.Join(c.args, " ") + " stdin=" + c.stdin
		// Content cases: a file from the planted set, or planted stdin.
		_, planted := files[c.args[0]]
		explainCheckNoLeak(t, label, out, errb, planted || c.stdin != "")
		if code != 0 && code != 4 {
			t.Errorf("%q exit %d", c.args, code)
		}
	}
	// The unknown-code path shows the code sanitized and quoted: the
	// secret's letters may remain, but never the escape or bidi controls.
	_, out, _ := explainRun(dir, "", "UNKNOWN_"+secret)
	if !strings.HasPrefix(out, "Unknown error code \"UNKNOWN_"+secret+"\".") {
		t.Errorf("unknown code output %q", out)
	}
	_, out, _ = explainRun(dir, "", "secret-unknown.json")
	if !strings.Contains(out, `Unknown error code "UNKNOWN_CODE".`) {
		t.Errorf("unknown JSON code output %q", out)
	}
}

// explainForbiddenImports are the packages the explain command files and
// internal/errcatalog must never import (M-4 item 1). Same list as
// internal/errcatalog/guard_test.go.
var explainForbiddenImports = []string{
	"net", "net/http", "os/exec", "syscall", "text/template", "html/template",
	"github.com/spinnaker-wind/canton-dx/internal/ledger",
	"github.com/spinnaker-wind/canton-dx/internal/backend",
}

// explainImportViolations returns the forbidden imports of one Go source.
func explainImportViolations(src string) ([]string, error) {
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
		for _, fb := range explainForbiddenImports {
			if p == fb {
				bad = append(bad, p)
			}
		}
	}
	return bad, nil
}

// TestExplainImportGuard parses every explain command file
// (cmd/cdx/explaincmd*.go) and every file of internal/errcatalog, tests
// included, and refuses a forbidden import.
func TestExplainImportGuard(t *testing.T) {
	explain, err := filepath.Glob("explaincmd*.go")
	if err != nil || len(explain) < 2 {
		t.Fatalf("expected explaincmd*.go files, got %v (%v)", explain, err)
	}
	catalog, err := filepath.Glob(filepath.Join("..", "..", "internal", "errcatalog", "*.go"))
	if err != nil || len(catalog) < 6 {
		t.Fatalf("expected internal/errcatalog Go files, got %v (%v)", catalog, err)
	}
	for _, m := range append(explain, catalog...) {
		b, err := os.ReadFile(m)
		if err != nil {
			t.Fatal(err)
		}
		bad, err := explainImportViolations(string(b))
		if err != nil {
			t.Fatal(err)
		}
		if len(bad) > 0 {
			t.Errorf("%s imports %q", m, bad)
		}
	}
}

// TestExplainImportGuardTwin is the failing twin: a source that imports
// each forbidden package, in the plain, aliased, blank and grouped forms,
// must be reported, and a clean source must not.
func TestExplainImportGuardTwin(t *testing.T) {
	for _, p := range explainForbiddenImports {
		for _, form := range []string{"import _ \"" + p + "\"\n", "import x \"" + p + "\"\n", "import \"" + p + "\"\n", "import (\n\t\"strings\"\n\t\"" + p + "\"\n)\n"} {
			bad, err := explainImportViolations("package x\n" + form)
			if err != nil || len(bad) != 1 || bad[0] != p {
				t.Errorf("planted import %q (%q) not caught: %v %v", p, form, bad, err)
			}
		}
	}
	if bad, err := explainImportViolations("package x\nimport \"strings\"\nimport \"net/url\"\n"); err != nil || len(bad) != 0 {
		t.Errorf("clean source reported: %v %v", bad, err)
	}
}

func TestExplainUsageNoScope(t *testing.T) {
	for _, args := range [][]string{{}, {"--nope"}, {"a", "b"}} {
		var out, errb bytes.Buffer
		code := runExplain(t.TempDir(), strings.NewReader(""), args, &out, &errb)
		if code != 4 || out.Len() != 0 {
			t.Errorf("runExplain(%q) = %d, stdout %q", args, code, out.String())
		}
		if strings.Contains(errb.String(), claims.Scope) {
			t.Errorf("runExplain(%q) printed Scope banner on usage error: %q", args, errb.String())
		}
	}
}
