// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"strings"
	"testing"
)

// secProbeOutcome decides what an environment that cannot run a namespace
// or read-only-barrier check does to that check (independent security review S7 LOW-1, fixed
// in M4-S11). It is the same rule as probeOutcome in
// internal/confine/kernel_linux_seccomp_test.go (independent security review S10 follow-up
// INFO), copied here because test helpers of another package cannot be
// imported.
//
// ci is the value of the environment variable CI, which GitHub Actions
// sets to "true". msg is the reason the check cannot run.
//
//   - On CI (ci == "true") a skip would hide that the check did not run,
//     so the check FAILS, with the reason in the message. The S11 scoring
//     needs 0 skipped for X7 on linux/amd64 and linux/arm64, and a CI run must not pass
//     while the bind-mount, netns or barrier checks were silently absent.
//   - Elsewhere the check skips with the explicit "SKIPPED: " message
//     (never a silent pass). ci.sh mcp-check reads that prefix and counts
//     the test as skipped, and its selftest runs a planted
//     namespaces-unavailable case that expects exactly this skip.
//
// It returns (skip message, fail message); exactly one of them is non-empty.
func secProbeOutcome(ci, msg string) (skip, fail string) {
	if ci == "true" {
		return "", "FAILED on CI: " + msg
	}
	return "SKIPPED: " + msg, ""
}

// secSelftestNamespaceMarker is the text of the fake unshare that
// ci.sh mcp-check-selftest puts first on PATH for its planted
// "namespaces unavailable" case (ci.sh, case 5). That case requires
// mcp-check to print SKIPPED and exit 0, and quickstart-verify runs
// mcp-check-selftest inside GitHub Actions, where CI=true. So when the
// reason carries this marker, the check keeps the SKIPPED result even on
// CI: the missing namespace is planted by the selftest on purpose, not a
// property of the runner. Any other reason fails on CI.
const secSelftestNamespaceMarker = "namespaces disabled by mcp-check-selftest"

// secSkipUnlessCI ends the calling test because the environment cannot run
// the check: it fails the test on CI and skips it elsewhere, using
// secProbeOutcome on the value of CI. why is the reason, without the
// "SKIPPED: " prefix. The one exception on CI is the planted
// mcp-check-selftest namespace failure (secSelftestNamespaceMarker).
func secSkipUnlessCI(t *testing.T, why string) {
	t.Helper()
	ci := os.Getenv("CI")
	if strings.Contains(why, secSelftestNamespaceMarker) {
		ci = ""
	}
	skip, fail := secProbeOutcome(ci, why)
	if fail != "" {
		t.Fatal(fail)
	}
	t.Skip(skip)
}

// Decision for M4-S11 (maintainer lead, 2026-12-16): on the GitHub-hosted
// ubuntu-24.04 runner, unprivileged user namespaces are restricted, and
// CI run 49843588618 showed the three namespace checks failing with
// "unshare: write failed /proc/self/uid_map: Operation not permitted".
// For exactly that failure on CI, the three namespace checks
// (TestSecBindMountCanaries, TestSecBindMountCanaryTwin,
// TestSecNoSocketFDNetNamespace) skip with the loud, greppable line
// "SKIPPED on CI (counted): userns unavailable: <exact reason>" instead of
// failing. The skip is counted, never a pass: ci.sh mcp-check counts it and
// reports SKIPPED, and the go job log shows it when the package output is
// printed.
//
// The bind-mount (X7 d) and netns (X7 e) coverage is therefore scored from
// the box run only, where user namespaces work and mcp-check must show
// 0 skipped. Any OTHER unshare failure on CI still fails the test.
//
// Follow-up (not this PR, no .github change here): enable unprivileged user
// namespaces on the hosted runner in a later workflow PR, for example with
// the Ubuntu 24.04 AppArmor sysctl kernel.apparmor_restrict_unprivileged_userns=0,
// and then remove this exception so the namespace checks fail on CI again.

// secUsernsUnavailableMarker is the error text unshare prints when the
// kernel refuses to write the uid map of a new user namespace.
const secUsernsUnavailableMarker = "write failed /proc/self/uid_map: Operation not permitted"

// secUsernsSkipLine returns the counted-skip line for a namespace check
// that cannot run, or "" when the normal rule applies. It applies only on
// CI (ci == "true"), only to the three namespace checks (namespace true),
// and only when the reason contains the uid_map EPERM text.
func secUsernsSkipLine(ci, why string, namespace bool) string {
	if ci == "true" && namespace && strings.Contains(why, secUsernsUnavailableMarker) {
		return "SKIPPED on CI (counted): userns unavailable: " + why
	}
	return ""
}

// secSkipUnlessCINamespace is secSkipUnlessCI for the three namespace
// checks, with the counted CI skip for unavailable user namespaces.
func secSkipUnlessCINamespace(t *testing.T, why string) {
	t.Helper()
	if line := secUsernsSkipLine(os.Getenv("CI"), why, true); line != "" {
		t.Skip(line)
	}
	secSkipUnlessCI(t, why)
}

// secRanOnCI writes a line that shows a namespace or barrier check really
// ran. The CI go job runs "go test" without -v, which hides t.Log output of
// passing tests, so on CI the line goes straight to the process standard
// error, which "go test" passes through to the job log. Off CI it is a
// normal t.Log, visible with -v.
func secRanOnCI(t *testing.T, what string) {
	t.Helper()
	if os.Getenv("CI") == "true" {
		_, _ = os.Stderr.WriteString("RAN on CI: " + t.Name() + ": " + what + "\n")
		return
	}
	t.Log("RAN: " + what)
}

// TestSecProbeOutcome pins the rule: on CI a check that cannot run fails;
// anywhere else it skips with the SKIPPED prefix that mcp-check counts.
// The failing twin is the off-CI row: if the function failed everywhere,
// that row would fail. TestSecUsernsSkipLine pins the counted CI skip.
func TestSecProbeOutcome(t *testing.T) {
	for _, c := range []struct {
		ci, wantSkip, wantFail string
	}{
		{"true", "", "FAILED on CI: unshare -rm does not work"},
		{"", "SKIPPED: unshare -rm does not work", ""},
		{"false", "SKIPPED: unshare -rm does not work", ""},
		{"TRUE", "SKIPPED: unshare -rm does not work", ""},
	} {
		skip, fail := secProbeOutcome(c.ci, "unshare -rm does not work")
		if skip != c.wantSkip || fail != c.wantFail {
			t.Errorf("CI=%q: got skip %q fail %q; want skip %q fail %q", c.ci, skip, fail, c.wantSkip, c.wantFail)
		}
	}
}

// TestSecUsernsSkipLine pins the counted CI skip: only on CI, only for the
// namespace checks, and only for the uid_map EPERM reason. Every other row
// returns "" so the normal rule (fail on CI) applies; those rows are the
// failing twins of a rule that skipped too much.
func TestSecUsernsSkipLine(t *testing.T) {
	userns := "unshare -rm does not work: unshare: write failed /proc/self/uid_map: Operation not permitted"
	want := "SKIPPED on CI (counted): userns unavailable: " + userns
	for _, c := range []struct {
		name, ci, why string
		namespace     bool
		want          string
	}{
		{"CI, namespace, uid_map EPERM", "true", userns, true, want},
		{"CI, namespace, other unshare failure", "true", "unshare -rm does not work: unshare: cannot change root group: Operation not permitted", true, ""},
		{"CI, namespace, unshare missing", "true", "unshare is not installed", true, ""},
		{"CI, barrier check, uid_map text", "true", userns, false, ""},
		{"not CI, namespace, uid_map EPERM", "", userns, true, ""},
	} {
		if got := secUsernsSkipLine(c.ci, c.why, c.namespace); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
