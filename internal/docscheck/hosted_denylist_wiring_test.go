// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

// M6-S4 workflow wiring test (see hosted_denylist_ci_test.go for the process tests).
//
// TestHostedDenylistWorkflowWiring reads .github/workflows/ci.yml,
// .github/workflows/quickstart-verify.yml and tooling/quickstart-run.sh as text and checks
// the M6-S4 wiring deterministically (no YAML library, no network):
//   - the denylist secret is passed only as a step environment variable, from
//     secrets.CDX_PUBLIC_SAFETY_DENYLIST, on the step that runs the public-safety test;
//   - CDX_PUBLIC_SAFETY_REQUIRE_DENYLIST uses the fork-aware expression that yields "1" on
//     same-repo events and "0" only on fork pull requests;
//   - tooling/quickstart-run.sh forwards the denylist into ./ci.sh all-go through the
//     inherited environment, never on an env command line;
//   - nothing echoes or prints the secret and no file enables shell tracing (set -x);
//   - least privilege (permissions: contents: read) and no pull_request_target.
// Planted twins (copies with one fault each) must be rejected.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// denylistSecretLine is the only allowed way to pass the secret: a step env assignment.
const denylistSecretLine = "CDX_PUBLIC_SAFETY_DENYLIST: $" + "{{ secrets.CDX_PUBLIC_SAFETY_DENYLIST }}"

// denylistRequireLine sets "0" only for a pull_request from another repository (a fork),
// and "1" for every other event (push, schedule, workflow_dispatch, same-repo pull request).
const denylistRequireLine = "CDX_PUBLIC_SAFETY_REQUIRE_DENYLIST: $" + "{{ (github.event_name == 'pull_request' && github.event.pull_request.head.repo.full_name != github.repository) && '0' || '1' }}"

// stepBlock returns the lines of the step whose "- name:" value equals stepName, from that
// line up to (not including) the next step line at the same indentation or any less
// indented line. It returns nil when the step is not found.
func stepBlock(yaml, stepName string) []string {
	lines := strings.Split(yaml, "\n")
	start, indent := -1, 0
	for i, l := range lines {
		trim := strings.TrimLeft(l, " ")
		if strings.HasPrefix(trim, "- name: ") && strings.TrimSpace(strings.TrimPrefix(trim, "- name: ")) == stepName {
			start = i
			indent = len(l) - len(trim)
			break
		}
	}
	if start < 0 {
		return nil
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		l := lines[i]
		if strings.TrimSpace(l) == "" {
			continue
		}
		ind := len(l) - len(strings.TrimLeft(l, " "))
		if ind < indent || (ind == indent && strings.HasPrefix(strings.TrimLeft(l, " "), "- ")) {
			end = i
			break
		}
	}
	return lines[start:end]
}

var printSecretRe = regexp.MustCompile(`(?i)\b(echo|printf|printenv|print)\b[^\n]*CDX_PUBLIC_SAFETY_DENYLIST`)

// checkHostedDenylistWiring returns a list of problems; empty means the wiring is correct.
func checkHostedDenylistWiring(ciYML, qsYML, qsRun string) []string {
	var probs []string
	add := func(format string, a ...any) { probs = append(probs, fmt.Sprintf(format, a...)) }

	for _, wf := range []struct {
		file, text, step string
	}{
		{"ci.yml", ciYML, "fmt, vet, test, build"},
		{"quickstart-verify.yml", qsYML, "Run docs/quickstart.md as written, then corpus-golden, then ci.sh all-go"},
	} {
		block := stepBlock(wf.text, wf.step)
		if block == nil {
			add("%s: step %q not found", wf.file, wf.step)
			continue
		}
		joined := strings.Join(block, "\n")
		if strings.Count(joined, denylistSecretLine) != 1 {
			add("%s: step %q must set CDX_PUBLIC_SAFETY_DENYLIST from secrets.CDX_PUBLIC_SAFETY_DENYLIST exactly once", wf.file, wf.step)
		}
		if strings.Count(joined, denylistRequireLine) != 1 {
			add("%s: step %q must set the fork-aware CDX_PUBLIC_SAFETY_REQUIRE_DENYLIST expression exactly once", wf.file, wf.step)
		}
		if strings.Count(wf.text, "secrets.CDX_PUBLIC_SAFETY_DENYLIST") != 1 {
			add("%s: secrets.CDX_PUBLIC_SAFETY_DENYLIST must be referenced exactly once (in the test step)", wf.file)
		}
		if regexp.MustCompile(`(?m)^\s*pull_request_target\s*:`).MatchString(wf.text) {
			add("%s: pull_request_target is not allowed", wf.file)
		}
		if !regexp.MustCompile(`(?m)^permissions:\n\s+contents: read\s*$`).MatchString(wf.text) {
			add("%s: top-level permissions must stay contents: read", wf.file)
		}
	}
	// quickstart-verify does not run on pull_request, so forks never reach it.
	if regexp.MustCompile(`(?m)^  pull_request\s*:`).MatchString(qsYML) {
		add("quickstart-verify.yml: unexpected pull_request trigger")
	}

	for _, f := range []struct{ name, text string }{{"ci.yml", ciYML}, {"quickstart-verify.yml", qsYML}, {"quickstart-run.sh", qsRun}} {
		for i, l := range strings.Split(f.text, "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), "#") {
				continue
			}
			if printSecretRe.MatchString(l) {
				add("%s:%d: a print command references CDX_PUBLIC_SAFETY_DENYLIST", f.name, i+1)
			}
			if strings.Contains(l, "set -x") {
				add("%s:%d: set -x would trace secret values", f.name, i+1)
			}
			if strings.Contains(l, "env -i") && strings.Contains(l, "CDX_PUBLIC_SAFETY") {
				add("%s:%d: denylist passed on the env command line", f.name, i+1)
			}
			if regexp.MustCompile(`envv\+=\(?"?CDX_PUBLIC_SAFETY`).MatchString(l) {
				add("%s:%d: denylist appended to env -i arguments", f.name, i+1)
			}
		}
	}

	// The quickstart runner starts all-go from env -i, so it must forward the denylist
	// through the inherited environment on the ci-all-go path.
	if !strings.Contains(qsRun, "ALLGO_CHILD='") {
		add("quickstart-run.sh: ALLGO_CHILD (denylist forwarding for all-go) is missing")
	}
	if !strings.Contains(qsRun, "if [[ \"$label\" == ci-all-go && \"$persist\" == 0 ]]; then") {
		add("quickstart-run.sh: the ci-all-go path without env -i arguments is missing")
	}
	if !regexp.MustCompile(`(?m)^\s*bash --noprofile --norc -c "\$ALLGO_CHILD" _`).MatchString(qsRun) {
		add("quickstart-run.sh: all-go is not launched through ALLGO_CHILD")
	}
	for _, v := range []string{envDenylistInline, envRequireDenylist} {
		if !strings.Contains(qsRun, "export "+v+"=\"$qs_") {
			add("quickstart-run.sh: ALLGO_CHILD does not re-export %s from a shell variable", v)
		}
	}
	if strings.Contains(qsRun, "read -r -d '' qs_kv") {
		add("quickstart-run.sh: NUL delimiter written as two single quotes inside ALLGO_CHILD")
	}
	return probs
}

func readRepoFileForTest(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root(t), filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestHostedDenylistWorkflowWiring(t *testing.T) {
	ci := readRepoFileForTest(t, ".github/workflows/ci.yml")
	qs := readRepoFileForTest(t, ".github/workflows/quickstart-verify.yml")
	run := readRepoFileForTest(t, "tooling/quickstart-run.sh")
	if probs := checkHostedDenylistWiring(ci, qs, run); len(probs) > 0 {
		t.Fatalf("hosted denylist wiring problems:\n%s", strings.Join(probs, "\n"))
	}

	twins := []struct {
		name        string
		ci, qs, run string
		wantSubstr  string
	}{
		{"ci_secret_removed", strings.Replace(ci, denylistSecretLine+"\n", "", 1), qs, run, "secrets.CDX_PUBLIC_SAFETY_DENYLIST"},
		{"ci_require_always_zero", strings.Replace(ci, denylistRequireLine, "CDX_PUBLIC_SAFETY_REQUIRE_DENYLIST: '0'", 1), qs, run, "fork-aware"},
		{"ci_require_hardcoded_one_without_fork_handling", strings.Replace(ci, denylistRequireLine, "CDX_PUBLIC_SAFETY_REQUIRE_DENYLIST: '1'", 1), qs, run, "fork-aware"},
		{"qs_secret_removed", ci, strings.Replace(qs, denylistSecretLine+"\n", "", 1), run, "secrets.CDX_PUBLIC_SAFETY_DENYLIST"},
		{"qs_require_removed", ci, strings.Replace(qs, denylistRequireLine+"\n", "", 1), run, "fork-aware"},
		{"ci_echo_secret", strings.Replace(ci, "        run: ./ci.sh fmt vet test build", "        run: echo \"$CDX_PUBLIC_SAFETY_DENYLIST\"\n        run: ./ci.sh fmt vet test build", 1), qs, run, "print command"},
		{"ci_pull_request_target", strings.Replace(ci, "\non:\n", "\non:\n  pull_request_target:\n", 1), qs, run, "pull_request_target"},
		{"runner_env_argv", ci, qs, strings.Replace(run, "bash --noprofile --norc -c \"$ALLGO_CHILD\" _", "env -i \"CDX_PUBLIC_SAFETY_DENYLIST=$CDX_PUBLIC_SAFETY_DENYLIST\" bash --noprofile --norc -c \"$ALLGO_CHILD\" _", 1), "command line"},
		{"runner_forwarding_removed", ci, qs, strings.ReplaceAll(run, "ALLGO_CHILD='", "OLD_CHILD='"), "ALLGO_CHILD"},
		{"runner_nul_delimiter_broken", ci, qs, strings.Replace(run, "read -r -d \"\" qs_kv", "read -r -d '' qs_kv", 1), "single quotes"},
	}
	for _, tw := range twins {
		t.Run("twin_"+tw.name, func(t *testing.T) {
			if tw.ci == ci && tw.qs == qs && tw.run == run {
				t.Fatalf("planted twin %s did not change anything", tw.name)
			}
			probs := checkHostedDenylistWiring(tw.ci, tw.qs, tw.run)
			if len(probs) == 0 {
				t.Fatalf("planted twin %s was not rejected", tw.name)
			}
			if !strings.Contains(strings.Join(probs, "\n"), tw.wantSubstr) {
				t.Fatalf("planted twin %s rejected for the wrong reason: %v", tw.name, probs)
			}
		})
	}
}
