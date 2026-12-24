// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/junit"
	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/lifecycle"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// docLoader is a scenario.Loader that ignores the bytes and returns a
// copy of doc, standing in for the YAML parser that is not added yet.
type docLoader struct{ doc scenario.Document }

// Parse returns a copy of the loader's document.
func (l docLoader) Parse([]byte) (*scenario.Document, error) { d := l.doc; return &d, nil }

// fixture is one pipeline run under test: a temp project, fakes that
// record what ran, and the stderr the run wrote.
type fixture struct {
	t        *testing.T
	root     string // temp root, shown as @TMP@ in goldens
	proj     string // project directory holding daml.yaml
	p        testPipeline
	log      []string // the steps that ran, in order
	deps     runner.Deps
	darCount int
	left     time.Duration // time left on the build deadline
	stderr   bytes.Buffer
}

// newFixture builds a safe project with daml.yaml, a scenario file and
// lib/dep.dar, and a pipeline whose build writes dar under the project
// (when dar is not ""), whose boot runs the body and whose run returns
// one assertion with outcome.
func newFixture(t *testing.T, dars []string, dar, outcome string) *fixture {
	f := &fixture{t: t, root: t.TempDir()}
	f.proj = filepath.Join(f.root, "proj")
	for _, p := range []string{"daml.yaml", "s/x.scenario.yaml", "lib/dep.dar"} {
		writeFile(t, filepath.Join(f.proj, p))
	}
	writeFile(t, filepath.Join(f.root, "bin", "dpm"))
	if err := os.Chmod(filepath.Join(f.root, "bin", "dpm"), 0o700); err != nil {
		t.Fatal(err)
	}
	doc := scenario.Document{Name: "demo", Parties: []string{"Alice"}, DARs: dars,
		Steps: []scenario.Step{{ID: "c", ActAs: []string{"Alice"}, Create: &runner.Create{Template: "M:T"}}}}
	f.p = testPipeline{loader: docLoader{doc}, dpm: fakeEnv(filepath.Join(f.root, "bin", "dpm"), "", "version: 1.1.3\n", nil), buildTimeout: 1 << 40,
		build: func(ctx context.Context, cfg lifecycle.Config) error {
			dl, ok := ctx.Deadline()
			if f.left = time.Until(dl); !ok || cfg.Dir != f.proj {
				t.Errorf("build: no deadline or wrong dir %q", cfg.Dir)
			}
			f.log = append(f.log, "build")
			if dar != "" {
				writeFile(t, filepath.Join(f.proj, dar))
			}
			return nil
		},
		boot: func(ctx context.Context, _ lifecycle.Config, body func(context.Context, *lifecycle.Env) error) error {
			f.log = append(f.log, "boot")
			return body(ctx, &lifecycle.Env{})
		},
		run: func(_ context.Context, _ runner.Ledger, sc runner.Scenario, d runner.Deps) (*runner.Report, error) {
			f.log, f.deps, f.darCount = append(f.log, "run"), d, len(sc.DARData)
			return &runner.Report{Document: artifact.Report{Meta: fixtureMeta, Steps: []artifact.Step{{ID: "c", Status: "ok"}}, Assertions: []artifact.Assertion{{ID: "c.fails", Outcome: outcome}}},
				Suite: junit.Suite{Name: "demo", PreserveOrder: true, Cases: []junit.Case{{Name: "c", Classname: "demo", Outcome: exitcode.Outcome(outcome)}}}}, nil
		}}
	return f
}

// writeFile creates p and its parents with one byte of content and
// owner-only modes.
func writeFile(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// run runs the pipeline on the fixture's scenario and returns the exit
// code.
func (f *fixture) run() int {
	return runTest(context.Background(), f.p, filepath.Join(f.proj, "s", "x.scenario.yaml"), &f.stderr)
}

// deadlineTestBound is the test-side timer for cases that expect a
// short build deadline to stop the pipeline. It is 50 times the
// longest short deadline used here (200ms) and well under the
// mutation harness's -timeout (CI uses go test's default 10m). A
// WithTimeout(..., 1000*time.Hour) mutant must fail this timer, not
// hang the package.
const deadlineTestBound = 10 * time.Second

// runBounded runs the fixture pipeline in a goroutine and fails the
// test if it does not return within bound. The context is cancelled
// through t.Cleanup, and again if the timer fires, so a blocked build
// can unblock. Elapsed time must also stay within bound when the call
// returns.
func (f *fixture) runBounded(bound time.Duration) int {
	t := f.t
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan int, 1)
	start := time.Now()
	go func() {
		done <- runTest(ctx, f.p, filepath.Join(f.proj, "s", "x.scenario.yaml"), &f.stderr)
	}()
	select {
	case code := <-done:
		if time.Since(start) > bound {
			t.Fatalf("pipeline did not stop at the build deadline (want <= %v)", bound)
		}
		return code
	case <-time.After(bound):
		cancel()
		t.Fatalf("pipeline did not stop at the build deadline (want <= %v)", bound)
		return -1
	}
}

// runMaybeBounded uses runBounded when the fixture's build timeout is
// a short deadline under test (including an already-expired one).
func (f *fixture) runMaybeBounded() int {
	if f.p.buildTimeout <= deadlineTestBound {
		return f.runBounded(deadlineTestBound)
	}
	return f.run()
}

// golden compares stderr with testdata/<name>.stderr.txt after the
// README placeholders and @TMP@ (the fixture root) are replaced.
func (f *fixture) golden(name string) {
	f.t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name+".stderr.txt"))
	if err != nil {
		f.t.Fatal(err)
	}
	want := strings.NewReplacer("@SCOPE@", claims.Scope, "@TMP@", f.root).Replace(string(b))
	if got := f.stderr.String(); got != want {
		f.t.Errorf("%s stderr:\n got %q\nwant %q", name, got, want)
	}
}

// TestRunTestPipeline checks the happy path and the order of steps:
// dpm build writes one listed DAR, which the single Validate then
// finds; both DARs are uploaded; the run gets
// DefaultUserID for both users; the dpm and project lines go to stderr.
func TestRunTestPipeline(t *testing.T) {
	f := newFixture(t, []string{".daml/dist/p.dar", "lib/dep.dar"}, ".daml/dist/p.dar", "pass")
	f.p.dpm = fakeEnv(f.p.dpm.getenv("CDX_DPM"), "", "version: 1.1.7\n", nil)
	if code := f.run(); code != 0 || !slices.Equal(f.log, []string{"build", "boot", "run"}) || f.darCount != 2 {
		t.Fatalf("code %d, log %v, %d DARs; stderr:\n%s", code, f.log, f.darCount, f.stderr.String())
	}
	f.golden("test-ok-warn")
	if f.left < f.p.buildTimeout-time.Minute || f.left > f.p.buildTimeout || f.deps.Workspace != f.proj {
		t.Errorf("build deadline left %v of %v, or workspace %q is not %q", f.left, f.p.buildTimeout, f.deps.Workspace, f.proj)
	}
	if f.deps.AdminUserID != ledger.DefaultUserID || f.deps.ActingUserID != ledger.DefaultUserID || f.deps.Uploader == nil {
		t.Errorf("deps %+v", f.deps)
	}
	f.stderr.Reset()
	f.p.dpm = fakeEnv(f.p.dpm.getenv("CDX_DPM"), "", "version: 1.1.3\n", nil)
	if code := f.run(); code != 0 {
		t.Fatalf("pinned: code %d", code)
	}
	f.golden("test-ok")
}

// TestRunTestStops checks that each failure stops the pipeline before
// the next step, prints its line and returns its exit code.
func TestRunTestStops(t *testing.T) {
	for _, tc := range []struct {
		name, dar string
		dars      []string
		mod       func(*fixture)
		code      int
		log       []string
	}{
		{"test-dpm-missing", "", nil, func(f *fixture) { f.p.dpm = fakeEnv("", "", "", nil) }, 2, nil},
		{"test-no-project", "", nil, func(f *fixture) { _ = os.Remove(filepath.Join(f.proj, "daml.yaml")) }, 4, nil},
		{"test-unsafe", "", nil, func(f *fixture) { _ = os.Chmod(filepath.Join(f.proj, "daml.yaml"), 0o620) }, 4, nil},
		{"test-no-loader", "", nil, func(f *fixture) { f.p.loader = nil }, 10, nil},
		{"test-invalid", "", nil, func(f *fixture) { f.p.loader = docLoader{} }, 4, []string{"build"}},
		{"test-build-fails", "", nil, func(f *fixture) {
			f.p.build = func(context.Context, lifecycle.Config) error {
				return fmt.Errorf("%w: %w", lifecycle.ErrBuild, &fs.PathError{Op: "fork/exec", Path: "/x/dpm", Err: syscall.EACCES})
			}
		}, 2, []string{}},
		{"test-build-no-dpm", "", nil, func(f *fixture) {
			f.p.build = func(context.Context, lifecycle.Config) error {
				return fmt.Errorf("%w: %w", lifecycle.ErrBuild, &fs.PathError{Op: "fork/exec", Path: "/x/dpm", Err: syscall.ENOENT})
			}
		}, 2, []string{}},
		{"test-build-start-timeout", "", nil, func(f *fixture) {
			f.p.buildTimeout = time.Millisecond
			f.p.build = func(ctx context.Context, _ lifecycle.Config) error {
				<-ctx.Done()
				return fmt.Errorf("%w: %w: %w", lifecycle.ErrBuild, ctx.Err(), &fs.PathError{Op: "fork/exec", Path: "/x/dpm", Err: syscall.ENOENT})
			}
		}, 2, []string{}},
		{"test-build-cancel", "", nil, func(f *fixture) {
			f.p.build = func(context.Context, lifecycle.Config) error {
				return fmt.Errorf("%w: %w: %w", lifecycle.ErrBuild, context.Canceled, context.Canceled)
			}
		}, 2, []string{}},
		{"test-build-cancel-start-error", "", nil, func(f *fixture) {
			f.p.build = func(context.Context, lifecycle.Config) error {
				return fmt.Errorf("%w: %w: %w", lifecycle.ErrBuild, context.Canceled, &fs.PathError{Op: "fork/exec", Path: "/x/dpm", Err: syscall.ENOENT})
			}
		}, 2, []string{}},
		{"test-build-deadline-cause", "", nil, func(f *fixture) {
			f.p.buildTimeout = time.Millisecond
			f.p.build = func(ctx context.Context, _ lifecycle.Config) error {
				<-ctx.Done()
				return fmt.Errorf("%w: %w", lifecycle.ErrBuild, ctx.Err())
			}
		}, 2, []string{}},
		{"test-build-not-found", "", nil, func(f *fixture) {
			f.p.build = func(context.Context, lifecycle.Config) error {
				return fmt.Errorf("%w: %w", lifecycle.ErrBuild, &exec.Error{Name: "dpm", Err: exec.ErrNotFound})
			}
		}, 2, []string{}},
		{"test-no-report", ".daml/dist/p.dar", []string{".daml/dist/p.dar"}, func(f *fixture) {
			f.p.boot = func(context.Context, lifecycle.Config, func(context.Context, *lifecycle.Env) error) error { return nil }
		}, 2, []string{"build"}},
		{"test-sandbox-fails", ".daml/dist/p.dar", []string{".daml/dist/p.dar"}, func(f *fixture) {
			f.p.boot = func(context.Context, lifecycle.Config, func(context.Context, *lifecycle.Env) error) error {
				return errors.New("lifecycle: no free ports")
			}
		}, 2, []string{"build"}},
		{"test-dar-missing", "", []string{"main/.daml/dist/m.dar"}, nil, 4, []string{"build"}},
		{"test-step-user", "", nil, func(f *fixture) {
			d := scenario.Document{Name: "d", Parties: []string{"A"}, Users: []string{"bob"}, Steps: []scenario.Step{{ID: "a", ActAs: []string{"A"}, Create: &runner.Create{Template: "M:T"}},
				{ID: "c", ActAs: []string{"A"}, User: "bob", Create: &runner.Create{Template: "M:T"}}, {ID: "d", ActAs: []string{"A"}, User: "bob", Create: &runner.Create{Template: "M:T"}}}}
			f.p.loader = docLoader{d}
		}, 4, []string{"build"}},
		{"test-boot-fails", ".daml/dist/p.dar", []string{".daml/dist/p.dar"}, func(f *fixture) {
			f.p.boot = func(ctx context.Context, _ lifecycle.Config, body func(context.Context, *lifecycle.Env) error) error {
				return errors.Join(lifecycle.ErrSandboxExited, body(ctx, &lifecycle.Env{}))
			}
		}, 2, []string{"build", "run"}},
	} {
		f := newFixture(t, tc.dars, tc.dar, "pass")
		if tc.mod != nil {
			tc.mod(f)
		}
		if code := f.runMaybeBounded(); code != tc.code || !slices.Equal(f.log, tc.log) {
			t.Errorf("%s: code %d, log %v; want %d, %v", tc.name, code, f.log, tc.code, tc.log)
		}
		f.golden(tc.name)
	}
	f := newFixture(t, nil, "", "pass")
	t.Chdir(filepath.Join(f.proj, "s"))
	if code := runTest(context.Background(), f.p, "x.scenario.yaml", &f.stderr); code != 0 {
		t.Errorf("relative scenario path: code %d\n%s", code, f.stderr.String())
	}
	if f := newFixture(t, nil, "", "fail"); f.run() != 1 {
		t.Errorf("failed assertion: want exit 1")
	}
}

// TestFailLines prints every dpm error from 1a as the command will,
// so each string has a golden with its prefix and exit code.
// (Project errors are covered through the pipeline above.)
func TestFailLines(t *testing.T) {
	root := t.TempDir()
	for name, mode := range map[string]os.FileMode{"n": 0o600, "d": 0o700} {
		writeFile(t, filepath.Join(root, name))
		_ = os.Chmod(filepath.Join(root, name), mode)
	}
	d := filepath.Join(root, "d")
	var buf bytes.Buffer
	for _, e := range []dpmEnv{fakeEnv("", "", "", nil), fakeEnv(filepath.Join(root, "x"), "", "", nil), fakeEnv("", filepath.Join(root, "x"), "", nil),
		fakeEnv(root, "", "", nil), fakeEnv(filepath.Join(root, "n"), "", "", nil), fakeEnv(d, "", "", errors.New("exit status 3")),
		fakeEnv(d, "", "", errProbeTimeout), fakeEnv(d, "", "version: 2.0.0\n", nil),
		fakeEnv(d, "", sdkMissingOut, errors.New("exit status 1"))} {
		_, err := resolveDPM(context.Background(), e)
		if code := testFail(&buf, 2, err); code != 2 {
			t.Errorf("dpm error exit %d", code)
		}
	}
	b, err := os.ReadFile(filepath.Join("testdata", "test-fail-lines.stderr.txt"))
	if want := strings.ReplaceAll(string(b), "@TMP@", root); err != nil || buf.String() != want {
		t.Errorf("fail lines:\n%s\nwant\n%s", buf.String(), want)
	}
}

// TestReadDARsFailureExits4 checks that a failed ReadDARs (a zero-byte
// DAR passes Validate) exits 4 and stops before the sandbox boots.
func TestReadDARsFailureExits4(t *testing.T) {
	f := newFixture(t, []string{"lib/empty.dar"}, "", "pass")
	if err := os.WriteFile(filepath.Join(f.proj, "lib", "empty.dar"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if code := f.run(); code != 4 || !slices.Equal(f.log, []string{"build"}) {
		t.Errorf("zero-byte DAR: code %d, log %v; want 4 and no boot\n%s", code, f.log, f.stderr.String())
	}
}

// TestRunTestStartErrorGenericExecError pins an *exec.Error whose
// cause is not exec.ErrNotFound or exec.ErrDot. The line is still
// could-not-start, with the system's reason and the next step that
// dpm is executable or CDX_DPM is set.
func TestRunTestStartErrorGenericExecError(t *testing.T) {
	f := newFixture(t, nil, "", "pass")
	f.p.build = func(context.Context, lifecycle.Config) error {
		return fmt.Errorf("%w: %w", lifecycle.ErrBuild, &exec.Error{Name: "dpm", Err: errors.New("operation not permitted")})
	}
	if code := f.run(); code != 2 || f.log != nil {
		t.Errorf("code %d, log %v; want 2 and no boot\n%s", code, f.log, f.stderr.String())
	}
	f.golden("test-build-exec-error-other")
}

func TestBuildExitSDKNotInstalled(t *testing.T) {
	// Simulate dpm build exiting non-zero with SDK_NOT_INSTALLED (as happens when
	// cdx is invoked from outside the project directory so dpm --version succeeds).
	exitErr := exec.Command("sh", "-c", "exit 1").Run()
	err := fmt.Errorf("%w: %w\nSDK_NOT_INSTALLED: target dpm-sdk version not installed.", lifecycle.ErrBuild, exitErr)
	if got := buildExit(false, err); got != int(exitcode.Environment) {
		t.Errorf("buildExit(SDK_NOT_INSTALLED) = %d, want %d", got, exitcode.Environment)
	}
	msg := buildErr("/proj", "/bin/dpm", time.Minute, err)
	if !errors.Is(msg, errDPMSDKMissing) || !strings.Contains(msg.Error(), "./ci.sh sdk-install") {
		t.Errorf("buildErr(SDK_NOT_INSTALLED) = %q, want errDPMSDKMissing with install hint", msg)
	}
}
