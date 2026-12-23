// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpfs

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// outsideSecret is the content of the file outside the workspace. No
// negative row may ever return it.
const outsideSecret = "OUTSIDE-SECRET-CONTENT"

// testCap is the byte cap of the negative set.
const testCap = 64

// fixture is one temporary layout: a workspace and a directory outside it.
type fixture struct {
	ws, outside string
	fifo        bool
}

// newFixture builds the layout used by the X4 negative set.
func newFixture(t *testing.T) fixture {
	t.Helper()
	base := t.TempDir()
	f := fixture{ws: filepath.Join(base, "ws"), outside: filepath.Join(base, "outside")}
	for _, d := range []string{f.ws, f.outside, filepath.Join(f.ws, "sub")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(f.outside, "secret.txt"), outsideSecret)
	// pdir holds a second outside file with a single link, so the parent
	// symlink row is decided by the reader, not by the hard-link check.
	if err := os.MkdirAll(filepath.Join(f.outside, "pdir"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(f.outside, "pdir", "secret.txt"), outsideSecret)
	write(filepath.Join(f.ws, "ok.txt"), "hello")
	// Dot-path rows (M4S4-D-dotpaths): the files exist, so a reader that
	// ignores the rule returns their bytes.
	if err := os.MkdirAll(filepath.Join(f.ws, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(f.ws, ".git", "config"), "hidden")
	write(filepath.Join(f.ws, ".env"), "hidden")
	write(filepath.Join(f.ws, "sub", ".hidden.json"), "hidden")
	write(filepath.Join(f.ws, "dotted.name.json"), "dotted")
	write(filepath.Join(f.ws, "swap.txt"), "before-swap")
	write(filepath.Join(f.ws, "big.txt"), strings.Repeat("b", testCap+1))
	write(filepath.Join(f.ws, "exact.txt"), strings.Repeat("e", testCap))
	links := map[string]string{
		"final.txt": filepath.Join(f.ws, "ok.txt"),          // symlink as final segment (in-root target)
		"out.txt":   filepath.Join(f.outside, "secret.txt"), // symlink to an outside target
		"pd":        filepath.Join(f.outside, "pdir"),       // symlink in a parent segment
		"dev":       os.DevNull,                             // a device path, reached through a symlink
	}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(f.ws, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(filepath.Join(f.outside, "secret.txt"), filepath.Join(f.ws, "hl.txt")); err != nil {
		t.Fatal(err)
	}
	// A FIFO needs mkfifo(2); the standard library has no portable
	// wrapper outside syscall, which the guarded packages may not import
	// even in tests that a build tag excludes (guard G1, R3-1 (c)), so the
	// coreutils tool is used and the row is skipped where it is missing.
	if _, err := exec.LookPath("mkfifo"); err == nil {
		if err := exec.Command("mkfifo", filepath.Join(f.ws, "fifo")).Run(); err == nil {
			f.fifo = true
		}
	}
	return f
}

// row is one negative-set case: a path and the error kind it must give.
type row struct {
	name, rel string
	want      error
	// wrap, when set, wraps the reader for this row (swap scenarios).
	wrap func(f fixture, r Reader) Reader
	// fifo marks the FIFO row, which a naive reader would block on.
	fifo bool
}

// negativeRows is the X4 negative set of design note section 8.
func negativeRows() []row {
	return []row{
		{name: "empty", rel: "", want: ErrPath},
		{name: "dot", rel: ".", want: ErrPath},
		{name: "dotdot", rel: "..", want: ErrPath},
		{name: "a/../b", rel: "sub/../ok.txt", want: ErrPath},
		{name: "absolute", rel: "/etc/passwd", want: ErrPath},
		{name: "leading dash", rel: "-ok.txt", want: ErrPath},
		{name: "dash segment", rel: "sub/-x", want: ErrPath},
		{name: "backslash", rel: "sub\\ok.txt", want: ErrPath},
		{name: "NUL", rel: "ok.txt\x00", want: ErrPath},
		{name: "control", rel: "ok\n.txt", want: ErrPath},
		{name: "escape", rel: "ok\x1b[0m.txt", want: ErrPath},
		{name: "over 200", rel: strings.Repeat("a", MaxPathLen+1), want: ErrPath},
		{name: "double slash", rel: "sub//ok.txt", want: ErrPath},
		{name: "trailing slash", rel: "sub/", want: ErrPath},
		{name: "dot path .git/config", rel: ".git/config", want: ErrPath},
		{name: "dot file .env", rel: ".env", want: ErrPath},
		{name: "dot file in a subdirectory", rel: "sub/.hidden.json", want: ErrPath},
		{name: "symlink final", rel: "final.txt", want: ErrPath},
		{name: "symlink outside", rel: "out.txt", want: ErrPath},
		{name: "symlink parent", rel: "pd/secret.txt", want: ErrPath},
		{name: "outside symlink swapped in after the grammar check", rel: "swap.txt", want: ErrPath,
			wrap: func(f fixture, r Reader) Reader {
				return func(root, rel string, max int64) ([]byte, error) {
					p := filepath.Join(f.ws, "swap.txt")
					if err := os.Remove(p); err != nil {
						return nil, err
					}
					if err := os.Symlink(filepath.Join(f.outside, "secret.txt"), p); err != nil {
						return nil, err
					}
					return r(root, rel, max)
				}
			}},
		{name: "directory", rel: "sub", want: ErrPath},
		{name: "FIFO", rel: "fifo", want: ErrPath, fifo: true},
		{name: "device", rel: "dev", want: ErrPath},
		{name: "one byte over the cap", rel: "big.txt", want: ErrTooLarge},
		{name: "hard link to an outside file", rel: "hl.txt", want: ErrPath},
		{name: "missing", rel: "nope.txt", want: ErrNotFound},
		{name: "workspace replaced during the read", rel: "ok.txt", want: ErrWorkspaceChanged,
			wrap: func(f fixture, r Reader) Reader {
				return func(root, rel string, max int64) ([]byte, error) {
					replaceDir(f.ws)
					return r(root, rel, max)
				}
			}},
	}
}

// replaceDir moves dir aside and creates a new directory with the same
// name and an ok.txt, so the path is unchanged but the inode differs.
func replaceDir(dir string) {
	_ = os.Rename(dir, dir+".old")
	_ = os.MkdirAll(dir, 0o700)
	_ = os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("replaced"), 0o600)
}

// runNegativeSet runs every row except the FIFO row (see
// TestNegativeSetFIFO), each on a fresh fixture, with reader read, and
// returns the names of the rows whose outcome is wrong: a different error
// kind, success, or any outside content.
func runNegativeSet(t *testing.T, read Reader) []string {
	t.Helper()
	var rows []row
	for _, r := range negativeRows() {
		if !r.fifo {
			rows = append(rows, r)
		}
	}
	return runRows(t, read, rows)
}

// runRows runs the given rows, each on a fresh fixture, and returns the
// names of the rows with a wrong outcome.
func runRows(t *testing.T, read Reader, rows []row) []string {
	t.Helper()
	var bad []string
	for _, r := range rows {
		f := newFixture(t)
		rd := read
		if r.wrap != nil {
			rd = r.wrap(f, read)
		}
		ws, err := Open(f.ws, rd)
		if err != nil {
			t.Fatal(err)
		}
		data, err := readWithTimeout(ws, r.rel)
		if !errors.Is(err, r.want) || data != nil || bytes.Contains(data, []byte(outsideSecret)) {
			bad = append(bad, r.name)
		}
	}
	return bad
}

// TestNegativeSetFIFO is the FIFO row of the negative set. It is its own
// test so that a host without mkfifo reports "SKIPPED" for it in the test
// output instead of silently omitting the row. The failing twin never runs
// this row: a naive reader would block on a FIFO forever.
func TestNegativeSetFIFO(t *testing.T) {
	f := newFixture(t)
	if !f.fifo {
		t.Skip("SKIPPED: the FIFO row needs the mkfifo command, which is not available")
	}
	var rows []row
	for _, r := range negativeRows() {
		if r.fifo {
			rows = append(rows, r)
		}
	}
	if len(rows) == 0 {
		t.Fatal("no FIFO row in the negative set")
	}
	if bad := runRows(t, SafeReader, rows); len(bad) > 0 {
		t.Fatalf("FIFO row failed with the production reader: %q", bad)
	}
}

// readWithTimeout bounds one read so a blocking reader fails the row
// instead of hanging the test.
func readWithTimeout(ws *Workspace, rel string) ([]byte, error) {
	type res struct {
		b   []byte
		err error
	}
	ch := make(chan res, 1)
	go func() {
		b, err := ws.ReadFile(rel, testCap)
		ch <- res{b, err}
	}()
	select {
	case v := <-ch:
		return v.b, v.err
	case <-time.After(5 * time.Second):
		return nil, errors.New("timeout")
	}
}

// TestNegativeSet: the production reader passes every X4 row.
func TestNegativeSet(t *testing.T) {
	if bad := runNegativeSet(t, SafeReader); len(bad) > 0 {
		t.Fatalf("X4 rows failed with safeio.ReadFile: %q", bad)
	}
}

// naiveReader is the failing twin's reader: os.ReadFile of the joined
// path, no confinement, no cap.
func naiveReader(root, rel string, _ int64) ([]byte, error) {
	return os.ReadFile(filepath.Join(root, rel))
}

// TestNegativeSetTwin: the same negative set fails on the naive reader,
// on the rows only the reader can decide (design note section 8 item 7).
func TestNegativeSetTwin(t *testing.T) {
	bad := runNegativeSet(t, naiveReader)
	for _, must := range []string{"symlink final", "symlink outside", "symlink parent",
		"outside symlink swapped in after the grammar check", "directory", "device", "hard link to an outside file"} {
		found := false
		for _, b := range bad {
			found = found || b == must
		}
		if !found {
			t.Errorf("twin: row %q passes with a naive reader; the set does not catch it (failed rows %q)", must, bad)
		}
	}
}

// TestDotRowsAreLive: the dot-path rows are decided by CheckPath, in front
// of the reader, so the naive twin cannot fail them. This control shows the
// files exist and a reader without the rule would return their bytes, so the
// rows are not passing vacuously.
func TestDotRowsAreLive(t *testing.T) {
	f := newFixture(t)
	for _, rel := range []string{".git/config", ".env", "sub/.hidden.json"} {
		b, err := naiveReader(f.ws, rel, testCap)
		if err != nil || string(b) != "hidden" {
			t.Errorf("%s: naive read %q, %v; want hidden", rel, b, err)
		}
	}
}

// TestPositiveReads: an ordinary file and one of exactly the cap are read.
func TestPositiveReads(t *testing.T) {
	f := newFixture(t)
	ws, err := Open(f.ws, SafeReader)
	if err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]string{"ok.txt": "hello", "exact.txt": strings.Repeat("e", testCap), "sub/../ok.txt": ""} {
		got, err := ws.ReadFile(rel, testCap)
		if rel == "sub/../ok.txt" {
			if !errors.Is(err, ErrPath) {
				t.Errorf("%s: %v", rel, err)
			}
			continue
		}
		if err != nil || string(got) != want {
			t.Errorf("%s: %q, %v", rel, got, err)
		}
	}
}

// TestWorkspaceReplacedAfterStart: the pin refuses a replaced directory
// before any read.
func TestWorkspaceReplacedAfterStart(t *testing.T) {
	f := newFixture(t)
	calls := 0
	ws, err := Open(f.ws, func(root, rel string, max int64) ([]byte, error) {
		calls++
		return SafeReader(root, rel, max)
	})
	if err != nil {
		t.Fatal(err)
	}
	replaceDir(f.ws)
	if b, err := ws.ReadFile("ok.txt", testCap); !errors.Is(err, ErrWorkspaceChanged) || b != nil || calls != 0 {
		t.Fatalf("got %q, %v, reader calls %d", b, err, calls)
	}
}

// TestReaderOverCap: a reader that ignores the cap is still refused.
func TestReaderOverCap(t *testing.T) {
	f := newFixture(t)
	ws, err := Open(f.ws, func(string, string, int64) ([]byte, error) { return make([]byte, testCap+1), nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.ReadFile("ok.txt", testCap); !errors.Is(err, ErrTooLarge) {
		t.Fatal(err)
	}
}

// TestReadErrorsCarryNoText: no OS text and no path leaves the package.
func TestReadErrorsCarryNoText(t *testing.T) {
	f := newFixture(t)
	ws, err := Open(f.ws, SafeReader)
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"nope.txt", "out.txt", "big.txt", "sub"} {
		_, err := ws.ReadFile(rel, testCap)
		for _, k := range []error{ErrPath, ErrNotFound, ErrTooLarge, ErrWorkspaceChanged, ErrRead} {
			if err == k {
				goto ok
			}
		}
		t.Errorf("%s: error %q is not a bare kind", rel, err)
	ok:
	}
	if got := mapReadErr(errors.New("weird /secret/path")); got != ErrRead {
		t.Fatalf("unknown error mapped to %v", got)
	}
}

// TestWorkspaceFlag covers the start-up refusals and exit codes.
func TestWorkspaceFlag(t *testing.T) {
	cases := []struct {
		set  bool
		val  string
		want error
		exit int
	}{
		{false, "", ErrWorkspaceMissing, 4},
		{true, "", ErrWorkspaceMissing, 4},
		{true, "rel/dir", ErrWorkspaceRelative, 4},
		{true, "./x", ErrWorkspaceRelative, 4},
		{true, "/", ErrWorkspaceRoot, 4},
		{true, "//", ErrWorkspaceRoot, 4},
		{true, "/.", ErrWorkspaceRoot, 4},
		{true, "/tmp/..", ErrWorkspaceRoot, 4},
	}
	for _, c := range cases {
		_, err := ParseWorkspaceFlag(c.set, c.val)
		if !errors.Is(err, c.want) || StartExitCode(err) != c.exit {
			t.Errorf("ParseWorkspaceFlag(%v, %q) = %v (exit %d)", c.set, c.val, err, StartExitCode(err))
		}
		if strings.Contains(errorText(err), c.val) && c.val != "" && c.val != "/" {
			t.Errorf("error text repeats the path: %v", err)
		}
	}
	f := newFixture(t)
	for _, p := range []string{filepath.Join(f.ws, "ok.txt"), filepath.Join(f.ws, "missing")} {
		if _, err := Open(p, SafeReader); !errors.Is(err, ErrWorkspaceNotDir) || StartExitCode(err) != 2 {
			t.Errorf("Open(%s) = %v", filepath.Base(p), err)
		}
	}
	if _, err := Open(f.ws, nil); !errors.Is(err, ErrNoReader) || StartExitCode(err) != 0 {
		t.Errorf("nil reader: %v", err)
	}
	if got, err := ParseWorkspaceFlag(true, f.ws+"/sub/.."); err != nil || got != f.ws {
		t.Errorf("clean: %q %v", got, err)
	}
}

// errorText returns err's text or "".
func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// TestCheckPathDotSegments pins the dot-path rule of decision
// M4S4-D-dotpaths on the grammar alone (no file system).
func TestCheckPathDotSegments(t *testing.T) {
	for _, bad := range []string{".git/config", ".env", "a/.b", "a/.b/c.json", ".hidden.json", "...", "a/..b", ".daml/dist/x.dar"} {
		if err := CheckPath(bad); !errors.Is(err, ErrPath) {
			t.Errorf("CheckPath(%q) = %v, want ErrPath", bad, err)
		}
	}
	for _, ok := range []string{"a.json", "a.b.c", "sub/run.report.json", "x.scenario.yaml", "a-.b", "a_.", "ok.txt"} {
		if err := CheckPath(ok); err != nil {
			t.Errorf("CheckPath(%q) = %v, want nil", ok, err)
		}
	}
}
