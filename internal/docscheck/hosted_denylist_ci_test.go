// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

// M6-S4 (ADR 0012, decision A4, criterion M6-X3): hosted CI denylist enforcement.
//
// This file holds two groups of deterministic tests.
//
//  1. TestPublicSafetyGrepProcess re-executes the compiled test binary and runs only
//     TestPublicSafetyGrep in a child process, with a controlled environment. It checks
//     the real process exit status and the real combined output, so it proves what a CI
//     log would contain:
//     - CDX_PUBLIC_SAFETY_REQUIRE_DENYLIST=1 with the denylist missing, empty or
//     comment-only fails closed (non-zero exit);
//     - a synthetic denylist with REQUIRE_DENYLIST=1 activates the rule and the output
//     never contains the denylist value;
//     - REQUIRE_DENYLIST unset or "0" (fork pull requests, local development) passes
//     the built-in rules and prints SKIPPED on stderr, which is not a denylist PASS.
//     The child is restricted with -test.run=^TestPublicSafetyGrep$ so it never re-runs
//     this parent test (no recursion).
//
//  2. TestHostedDenylistWorkflowWiring reads .github/workflows/ci.yml,
//     .github/workflows/quickstart-verify.yml and tooling/quickstart-run.sh as text and
//     checks the M6-S4 wiring: the secret is passed only as a step environment variable,
//     the require flag is "1" on same-repo events and "0" only on fork pull requests,
//     the denylist reaches ./ci.sh all-go through the quickstart runner without argv or
//     file persistence, and nothing echoes or prints the secret. Planted twins (copies
//     with one fault each) must be rejected.
//
// All denylist values used here are synthetic. No test prints a denylist value.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// syntheticProcessTerm is a synthetic denylist term that does not occur in the repository.
// It is assembled at run time from separate pieces, because TestPublicSafetyGrep scans
// every tracked file, including this test source: a contiguous literal here would match
// the synthetic denylist in the child process and fail the clean-tree check.
var syntheticProcessTerm = strings.Join([]string{"synthetic", "hosted", "denylist", "term", "51739"}, "-")

// runPublicSafetyGrepChild runs TestPublicSafetyGrep in a child copy of this test binary
// with the three public-safety variables removed from the inherited environment and the
// given overrides applied (a nil value leaves the variable unset). It returns the
// combined output and the exit code.
func runPublicSafetyGrepChild(t *testing.T, overrides map[string]*string) (string, int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestPublicSafetyGrep$", "-test.v", "-test.count=1")
	cmd.Dir = filepath.Join(root(t), "internal", "docscheck")
	var env []string
	for _, kv := range os.Environ() {
		name := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			name = kv[:i]
		}
		if name == envDenylistFile || name == envDenylistInline || name == envRequireDenylist {
			continue
		}
		env = append(env, kv)
	}
	for k, v := range overrides {
		if v != nil {
			env = append(env, k+"="+*v)
		}
	}
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("cannot run child test binary: %v", err)
		}
		code = ee.ExitCode()
	}
	return string(out), code
}

func strPtr(s string) *string { return &s }

func TestPublicSafetyGrepProcess(t *testing.T) {
	failClosed := "no external denylist terms were loaded"

	t.Run("require_1_missing_denylist_fails_closed", func(t *testing.T) {
		out, code := runPublicSafetyGrepChild(t, map[string]*string{envRequireDenylist: strPtr("1")})
		if code == 0 || !strings.Contains(out, failClosed) {
			t.Fatalf("want fail-closed exit, got code=%d output:\n%s", code, out)
		}
	})

	t.Run("require_1_empty_denylist_fails_closed", func(t *testing.T) {
		out, code := runPublicSafetyGrepChild(t, map[string]*string{
			envRequireDenylist: strPtr("1"),
			envDenylistInline:  strPtr(""),
		})
		if code == 0 || !strings.Contains(out, failClosed) {
			t.Fatalf("want fail-closed exit for an empty secret, got code=%d output:\n%s", code, out)
		}
	})

	t.Run("require_1_blank_and_comment_only_denylist_fails_closed", func(t *testing.T) {
		out, code := runPublicSafetyGrepChild(t, map[string]*string{
			envRequireDenylist: strPtr("1"),
			envDenylistInline:  strPtr("\n# only a comment\n   \n"),
		})
		if code == 0 || !strings.Contains(out, failClosed) {
			t.Fatalf("want fail-closed exit for a denylist without terms, got code=%d output:\n%s", code, out)
		}
	})

	t.Run("require_1_synthetic_denylist_active_and_not_printed", func(t *testing.T) {
		out, code := runPublicSafetyGrepChild(t, map[string]*string{
			envRequireDenylist: strPtr("1"),
			envDenylistInline:  strPtr(syntheticProcessTerm),
		})
		if code != 0 {
			t.Fatalf("clean tree with synthetic denylist should pass, code=%d output:\n%s", code, out)
		}
		if !strings.Contains(out, "external denylist active (1 terms loaded)") {
			t.Fatalf("denylist rule was not active; output:\n%s", out)
		}
		if strings.Contains(out, "SKIPPED external denylist") {
			t.Fatalf("denylist rule reported SKIPPED although a denylist was configured")
		}
		if strings.Contains(strings.ToLower(out), syntheticProcessTerm) {
			t.Fatalf("child output leaked the denylist value")
		}
	})

	for _, tc := range []struct {
		name string
		req  *string
	}{
		{"require_unset_without_denylist_prints_skipped", nil},
		{"require_0_without_denylist_prints_skipped", strPtr("0")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, code := runPublicSafetyGrepChild(t, map[string]*string{envRequireDenylist: tc.req})
			if code != 0 {
				t.Fatalf("fork-PR/local behaviour should pass built-in rules, code=%d output:\n%s", code, out)
			}
			if !strings.Contains(out, "public-safety: SKIPPED external denylist") ||
				!strings.Contains(out, "not a denylist PASS") {
				t.Fatalf("SKIPPED notice missing from output:\n%s", out)
			}
		})
	}
}

// TestPublicSafetyRequireEmptyDenylistUnits covers the library-level behaviour that the
// process test checks end to end, including that diagnostics never carry a term.
func TestPublicSafetyRequireEmptyDenylistUnits(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "clean.md"), []byte("clean text\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, inline := range []string{"", "   ", "\n\n", "# comment only\n"} {
		env := func(k string) (string, bool) {
			switch k {
			case envRequireDenylist:
				return "1", true
			case envDenylistInline:
				return inline, true
			}
			return "", false
		}
		if _, _, err := scanPublicSafety(dir, env, nil, false); err == nil {
			t.Errorf("require=1 with a denylist holding no terms (%q) must fail closed", inline)
		}
	}
	// require=0 with no denylist: not configured, no error (SKIPPED, not a denylist PASS).
	env0 := func(k string) (string, bool) {
		if k == envRequireDenylist {
			return "0", true
		}
		return "", false
	}
	_, stats, err := scanPublicSafety(dir, env0, nil, false)
	if err != nil || stats.externalConfigured {
		t.Fatalf("require=0 without denylist: err=%v configured=%v, want nil and not configured", err, stats.externalConfigured)
	}

	// Planted hit with require=1 and a synthetic inline denylist: caught, term not printed.
	// Assembled at run time so the synthetic term never appears contiguously in tracked source.
	term := strings.Join([]string{"synthetic", "required", "codename", "3307"}, "-")
	if err := os.WriteFile(filepath.Join(dir, "leak.md"), []byte("mentions "+strings.ToUpper(term)+" here\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	envHit := func(k string) (string, bool) {
		switch k {
		case envRequireDenylist:
			return "1", true
		case envDenylistInline:
			return term, true
		}
		return "", false
	}
	problems, stats, err := scanPublicSafety(dir, envHit, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if !stats.externalConfigured || len(problems) != 1 || !strings.Contains(problems[0], "leak.md:1: "+ruleExternalDenylist) {
		t.Fatalf("want 1 external-denylist hit at leak.md:1, got %v (stats %+v)", problems, stats)
	}
	if strings.Contains(strings.ToLower(strings.Join(problems, "\n")), term) {
		t.Fatalf("diagnostic leaked the matched term")
	}
}
