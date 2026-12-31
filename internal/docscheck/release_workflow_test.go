// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

// M6-S8 release workflow wiring test (ADR 0012 section 3, decision A2).
//
// TestReleaseWorkflowWiring reads .github/workflows/release.yml, the
// build-only release workflow, and checks it against the independent security review intake
// conditions for actions/upload-artifact v7.0.2 (conditions 1 to 6):
//
//  1. Every "uses:" line names an action pinned to a full 40-character commit
//     SHA, and the only actions are actions/checkout (the ci.yml pin) and
//     actions/upload-artifact at the approved pin.
//  2. The upload-artifact step sets every input explicitly: name
//     canton-dx-release-${{ github.sha }}, path the dedicated staging
//     directory, if-no-files-found: error, include-hidden-files: false,
//     overwrite: false, retention-days: 7 (never above 14), archive: true.
//  3. The upload path is the dedicated staging directory under the runner
//     temp directory, never the checkout or the workspace root, and a
//     pre-upload hygiene gate step runs before the upload. The gate script is
//     extracted from the workflow and executed against a clean staging
//     directory (must pass) and against planted twins: a symlink, a hidden
//     entry, a subdirectory, an unexpected file, an empty directory, a
//     missing SHA256SUMS, a staging directory that is itself a symlink, and a
//     staging directory inside the checkout (each must fail).
//  4. Top-level permissions are exactly contents: read, no job or step raises
//     permissions, and every checkout sets persist-credentials: false.
//  5. workflow_dispatch is the only trigger; the version input reaches the
//     shell only through a step env variable and is validated there; no run
//     script contains an ${{ ... }} expression; no step tags, publishes,
//     releases or signs.
//  6. No ${{ secrets.* }} expression appears anywhere.
//
// Planted failing twins (copies of the workflow with exactly one fault) must
// each be rejected by checkReleaseWorkflow.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const releaseWorkflowPath = ".github/workflows/release.yml"

// Approved pins (full commit SHAs).
const (
	releaseCheckoutPin = "actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1"
	releaseUploadPin   = "actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9"
)

// releaseStagePath is the only directory the upload step may upload.
const releaseStagePath = "${{ runner.temp }}/cdx-release-stage"

const releaseGateStep = "Pre-upload staging hygiene gate"

// exprOpen is the GitHub expression opener, assembled so the test source
// stays readable.
var exprOpen = "$" + "{{"

type releaseStep struct {
	Name string            `yaml:"name"`
	Uses string            `yaml:"uses"`
	Run  string            `yaml:"run"`
	With map[string]string `yaml:"with"`
	Env  map[string]string `yaml:"env"`
	Perm any               `yaml:"permissions"`
}

type releaseJob struct {
	Permissions any               `yaml:"permissions"`
	Env         map[string]string `yaml:"env"`
	Steps       []releaseStep     `yaml:"steps"`
}

type releaseWorkflow struct {
	On          map[string]any        `yaml:"on"`
	Env         map[string]string     `yaml:"env"`
	Permissions map[string]string     `yaml:"permissions"`
	Jobs        map[string]releaseJob `yaml:"jobs"`
}

var (
	pinnedUseRe  = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+(/[A-Za-z0-9_./-]+)?@[0-9a-f]{40}$`)
	secretExprRe = regexp.MustCompile(regexp.QuoteMeta(exprOpen) + `\s*secrets\b`)
	publishRe    = regexp.MustCompile(`(^|[^[:alnum:]_-])(git[[:space:]]+(tag|push)|gh[[:space:]]+(release|api)|cosign|gpg|softprops/action-gh-release|actions/create-release|docker[[:space:]]+push|dpm[[:space:]]+publish)([^[:alnum:]_-]|$)`)
)

// releaseStepsInOrder returns every step of every job, jobs sorted by name
// for determinism (the workflow has exactly one job).
func releaseStepsInOrder(wf releaseWorkflow) []releaseStep {
	names := make([]string, 0, len(wf.Jobs))
	for n := range wf.Jobs {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []releaseStep
	for _, n := range names {
		out = append(out, wf.Jobs[n].Steps...)
	}
	return out
}

// checkReleaseWorkflow returns the list of problems found in the workflow
// text; an empty list means every static check passed.
func checkReleaseWorkflow(text string) []string {
	var probs []string
	add := func(format string, a ...any) { probs = append(probs, fmt.Sprintf(format, a...)) }

	var wf releaseWorkflow
	if err := yaml.Unmarshal([]byte(text), &wf); err != nil {
		return []string{fmt.Sprintf("release.yml does not parse as YAML: %v", err)}
	}

	// Condition 6: no secrets anywhere (comments included).
	if secretExprRe.MatchString(text) || strings.Contains(text, "secrets.") {
		add("condition 6: release.yml references a secret")
	}

	// Condition 5: workflow_dispatch is the only trigger.
	if len(wf.On) != 1 {
		var keys []string
		for k := range wf.On {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		add("condition 5: triggers must be exactly [workflow_dispatch], got %v", keys)
	} else if _, ok := wf.On["workflow_dispatch"]; !ok {
		add("condition 5: the only trigger must be workflow_dispatch")
	}
	for _, bad := range []string{"pull_request", "pull_request_target", "workflow_run", "push", "release", "schedule"} {
		if _, ok := wf.On[bad]; ok {
			add("condition 5: forbidden trigger %s", bad)
		}
	}

	// Condition 4: least privilege.
	if len(wf.Permissions) != 1 || wf.Permissions["contents"] != "read" {
		add("condition 4: top-level permissions must be exactly contents: read, got %v", wf.Permissions)
	}
	for name, job := range wf.Jobs {
		if job.Permissions != nil {
			add("condition 4: job %s sets its own permissions", name)
		}
	}
	if len(wf.Jobs) != 1 {
		add("release.yml must have exactly one job, got %d", len(wf.Jobs))
	}

	steps := releaseStepsInOrder(wf)
	gateIdx, uploadIdx, checkoutCount := -1, -1, 0
	for i, s := range steps {
		if s.Perm != nil {
			add("condition 4: step %d sets permissions", i)
		}
		if s.Uses != "" {
			// Condition 1: full SHA pins, approved actions only.
			if !pinnedUseRe.MatchString(s.Uses) {
				add("condition 1: action is not pinned to a full 40-character commit SHA: %s", s.Uses)
			}
			if s.Uses != releaseCheckoutPin && s.Uses != releaseUploadPin {
				add("condition 1: unapproved action: %s", s.Uses)
			}
			if strings.HasPrefix(s.Uses, "actions/checkout@") {
				checkoutCount++
				if s.With["persist-credentials"] != "false" {
					add("condition 4: checkout step must set persist-credentials: false")
				}
			}
			if strings.HasPrefix(s.Uses, "actions/upload-artifact@") {
				if uploadIdx >= 0 {
					add("condition 2: more than one upload-artifact step")
				}
				uploadIdx = i
				if s.Uses != releaseUploadPin {
					add("condition 1: upload-artifact is not at the approved pin: %s", s.Uses)
				}
				// Condition 2: explicit inputs.
				want := map[string]string{
					"name":                 "canton-dx-release-" + exprOpen + " github.sha }}",
					"path":                 releaseStagePath,
					"if-no-files-found":    "error",
					"include-hidden-files": "false",
					"overwrite":            "false",
					"retention-days":       "7",
					"archive":              "true",
				}
				for k, v := range want {
					got, ok := s.With[k]
					if !ok {
						add("condition 2: upload-artifact input %s is not set explicitly", k)
						continue
					}
					if got != v {
						add("condition 2: upload-artifact input %s is %q, want %q", k, got, v)
					}
				}
				for k := range s.With {
					if _, ok := want[k]; !ok {
						add("condition 2: unexpected upload-artifact input %s", k)
					}
				}
			}
		}
		if s.Name == releaseGateStep {
			gateIdx = i
		}
		if s.Run != "" {
			// Condition 5: no expression of any kind inside a run script.
			if strings.Contains(s.Run, exprOpen) {
				add("condition 5: step %q expands an expression inside its run script", s.Name)
			}
			for _, line := range strings.Split(s.Run, "\n") {
				if strings.HasPrefix(strings.TrimSpace(line), "#") {
					continue
				}
				if publishRe.MatchString(line) {
					add("condition 5: step %q contains a tag, publish, release or signing command: %s", s.Name, strings.TrimSpace(line))
				}
			}
			trimmed := strings.TrimSpace(s.Run)
			if !strings.Contains(s.Run, "set -euo pipefail") && !strings.HasPrefix(trimmed, "./ci.sh ") && trimmed != "go mod download" {
				add("step %q does not use set -euo pipefail", s.Name)
			}
		}
	}
	if checkoutCount == 0 {
		add("condition 4: no actions/checkout step found")
	}
	if uploadIdx < 0 {
		add("condition 2: no upload-artifact step found")
	}

	// The runner context is not available in workflow-level or job-level env;
	// a ${{ runner.* }} reference there makes GitHub reject the workflow at
	// startup (startup_failure, 0 jobs). It is allowed only inside steps.
	for k, v := range wf.Env {
		if strings.Contains(v, exprOpen+" runner.") {
			add("workflow-level env %s references the runner context, which is unavailable there", k)
		}
	}
	for name, job := range wf.Jobs {
		for k, v := range job.Env {
			if strings.Contains(v, exprOpen+" runner.") {
				add("job %s env %s references the runner context, which is unavailable there", name, k)
			}
		}
	}

	// Condition 3: dedicated staging directory and gate before upload.
	// STAGE and BUILD_OUT are exported to GITHUB_ENV from RUNNER_TEMP by a step.
	exported := strings.Join(func() []string {
		var r []string
		for _, s := range steps {
			r = append(r, s.Run)
		}
		return r
	}(), "\n")
	for _, needle := range []string{
		`echo "STAGE=${RUNNER_TEMP}/cdx-release-stage" >> "$GITHUB_ENV"`,
		`echo "BUILD_OUT=${RUNNER_TEMP}/cdx-release-build" >> "$GITHUB_ENV"`,
		`[[ -n "${RUNNER_TEMP:-}" ]]`,
	} {
		if !strings.Contains(exported, needle) {
			add("condition 3: no step exports %q", needle)
		}
	}
	if gateIdx < 0 {
		add("condition 3: pre-upload hygiene gate step %q not found", releaseGateStep)
	} else if uploadIdx >= 0 && gateIdx >= uploadIdx {
		add("condition 3: hygiene gate must run before the upload step")
	}
	if gateIdx >= 0 {
		gate := steps[gateIdx].Run
		for _, needle := range []string{
			`find "$STAGE" -type l`,
			`find "$STAGE" -mindepth 1 -name '.*'`,
			`find "$STAGE" -mindepth 1 -type d`,
			"unexpected file in staging directory",
			"staging directory is empty",
			"SHA256SUMS is missing",
		} {
			if !strings.Contains(gate, needle) {
				add("condition 3: hygiene gate lacks check %q", needle)
			}
		}
	}

	// Condition 5: the version input is passed through env and validated.
	validated := false
	for _, s := range steps {
		if s.Env["RELEASE_VERSION"] == exprOpen+" inputs.version }}" {
			if strings.Contains(s.Run, `=~ ^[0-9]+\.[0-9]+\.[0-9]+`) {
				validated = true
			}
		}
	}
	if !validated {
		add("condition 5: no step passes inputs.version through env RELEASE_VERSION and validates it with a regex")
	}

	// The build must use the in-repo release script and verify its output.
	joined := ""
	for _, s := range steps {
		joined += s.Run + "\n"
	}
	for _, needle := range []string{
		`tooling/release-dry-run.sh --version "$RELEASE_VERSION" --out-dir "$BUILD_OUT"`,
		`tooling/release-dry-run.sh --verify-dir "$BUILD_OUT"`,
		`tooling/release-dry-run.sh --verify-dir "$STAGE"`,
	} {
		if !strings.Contains(joined, needle) {
			add("build step lacks %q", needle)
		}
	}
	return probs
}

// releaseGateScript returns the run script of the hygiene gate step.
func releaseGateScript(t *testing.T, text string) string {
	t.Helper()
	var wf releaseWorkflow
	if err := yaml.Unmarshal([]byte(text), &wf); err != nil {
		t.Fatalf("parse release.yml: %v", err)
	}
	for _, s := range releaseStepsInOrder(wf) {
		if s.Name == releaseGateStep {
			return s.Run
		}
	}
	t.Fatalf("step %q not found", releaseGateStep)
	return ""
}

// runReleaseGate executes the gate script with STAGE, RELEASE_VERSION and
// GITHUB_WORKSPACE set, and returns its exit status and combined output.
func runReleaseGate(t *testing.T, script, stage, workspace string) (int, string) {
	t.Helper()
	cmd := exec.Command("bash", "-c", script)
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"STAGE=" + stage,
		"RELEASE_VERSION=0.1.0",
		"GITHUB_WORKSPACE=" + workspace,
	}
	out, err := cmd.CombinedOutput()
	if err == nil {
		return 0, string(out)
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), string(out)
	}
	t.Fatalf("run gate: %v", err)
	return -1, string(out)
}

var releaseFiles = []string{
	"SHA256SUMS",
	"cdx_0.1.0_darwin_arm64.tar.gz",
	"cdx_0.1.0_linux_amd64.tar.gz",
	"cdx_0.1.0_linux_arm64.tar.gz",
	"cdx_0.1.0_darwin_arm64.cdx.json",
	"cdx_0.1.0_linux_amd64.cdx.json",
	"cdx_0.1.0_linux_arm64.cdx.json",
}

// makeReleaseStage creates a fresh staging directory with the seven expected
// release files and a separate fake checkout directory.
func makeReleaseStage(t *testing.T) (stage, workspace string) {
	t.Helper()
	base := t.TempDir()
	stage = filepath.Join(base, "cdx-release-stage")
	workspace = filepath.Join(base, "checkout")
	for _, d := range []string{stage, workspace} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range releaseFiles {
		if err := os.WriteFile(filepath.Join(stage, f), []byte("fixture "+f+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return stage, workspace
}

func TestReleaseWorkflowWiring(t *testing.T) {
	text := readRepoFileForTest(t, releaseWorkflowPath)
	if probs := checkReleaseWorkflow(text); len(probs) != 0 {
		t.Fatalf("release.yml wiring problems:\n  %s", strings.Join(probs, "\n  "))
	}

	script := releaseGateScript(t, text)
	stage, ws := makeReleaseStage(t)
	if rc, out := runReleaseGate(t, script, stage, ws); rc != 0 {
		t.Fatalf("hygiene gate rejected a clean staging directory (rc=%d):\n%s", rc, out)
	}

	twins := []struct {
		name  string
		plant func(t *testing.T, stage, ws string) string // returns the STAGE to test
	}{
		{"symlink", func(t *testing.T, stage, ws string) string {
			if err := os.Symlink("SHA256SUMS", filepath.Join(stage, "cdx_0.1.0_linux_amd64.tar.gz.link")); err != nil {
				t.Fatal(err)
			}
			return stage
		}},
		{"dotfile", func(t *testing.T, stage, ws string) string {
			if err := os.WriteFile(filepath.Join(stage, ".hidden"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			return stage
		}},
		{"subdirectory", func(t *testing.T, stage, ws string) string {
			if err := os.Mkdir(filepath.Join(stage, "nested"), 0o755); err != nil {
				t.Fatal(err)
			}
			return stage
		}},
		{"unexpected_file", func(t *testing.T, stage, ws string) string {
			if err := os.WriteFile(filepath.Join(stage, "modules_linux_amd64.txt"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			return stage
		}},
		{"empty", func(t *testing.T, stage, ws string) string {
			for _, f := range releaseFiles {
				if err := os.Remove(filepath.Join(stage, f)); err != nil {
					t.Fatal(err)
				}
			}
			return stage
		}},
		{"missing_sha256sums", func(t *testing.T, stage, ws string) string {
			if err := os.Remove(filepath.Join(stage, "SHA256SUMS")); err != nil {
				t.Fatal(err)
			}
			return stage
		}},
		{"missing_archive", func(t *testing.T, stage, ws string) string {
			if err := os.Remove(filepath.Join(stage, "cdx_0.1.0_darwin_arm64.tar.gz")); err != nil {
				t.Fatal(err)
			}
			return stage
		}},
		{"stage_is_symlink", func(t *testing.T, stage, ws string) string {
			link := stage + "-link"
			if err := os.Symlink(stage, link); err != nil {
				t.Fatal(err)
			}
			return link
		}},
		{"stage_missing", func(t *testing.T, stage, ws string) string {
			return stage + "-does-not-exist"
		}},
		{"stage_inside_checkout", func(t *testing.T, stage, ws string) string {
			inside := filepath.Join(ws, "staged")
			if err := os.Mkdir(inside, 0o755); err != nil {
				t.Fatal(err)
			}
			for _, f := range releaseFiles {
				b, err := os.ReadFile(filepath.Join(stage, f))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(inside, f), b, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			return inside
		}},
	}
	for _, tw := range twins {
		t.Run("gate_twin_"+tw.name, func(t *testing.T) {
			stage, ws := makeReleaseStage(t)
			target := tw.plant(t, stage, ws)
			rc, out := runReleaseGate(t, script, target, ws)
			if rc == 0 {
				t.Fatalf("hygiene gate accepted planted twin %s:\n%s", tw.name, out)
			}
			t.Logf("twin %s rejected (rc=%d): %s", tw.name, rc, strings.TrimSpace(out))
		})
	}
}

// replaceOnceRelease replaces exactly one occurrence of old; the test fails
// if old does not occur exactly once, so a twin can never silently be a no-op.
func replaceOnceRelease(t *testing.T, text, old, new string) string {
	t.Helper()
	if n := strings.Count(text, old); n != 1 {
		t.Fatalf("twin source %q occurs %d times, want exactly 1", old, n)
	}
	return strings.Replace(text, old, new, 1)
}

func TestReleaseWorkflowPlantedTwins(t *testing.T) {
	text := readRepoFileForTest(t, releaseWorkflowPath)
	uploadUses := "uses: " + releaseUploadPin
	twins := []struct {
		name string
		mut  func(t *testing.T, s string) string
	}{
		{"unpinned_upload_tag", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, uploadUses, "uses: actions/upload-artifact@v7")
		}},
		{"unpinned_checkout_tag", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, "uses: "+releaseCheckoutPin, "uses: actions/checkout@v7")
		}},
		{"short_sha_pin", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, uploadUses, "uses: actions/upload-artifact@cf430e0")
		}},
		{"unapproved_action", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, "uses: "+releaseCheckoutPin, "uses: actions/setup-go@d35c59abb061a4a6fb18e82ac0862c26744d6ab5")
		}},
		{"missing_overwrite_false", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, "          overwrite: false\n", "")
		}},
		{"overwrite_true", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, "          overwrite: false\n", "          overwrite: true\n")
		}},
		{"retention_days_30", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, "          retention-days: 7\n", "          retention-days: 30\n")
		}},
		{"missing_include_hidden_files", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, "          include-hidden-files: false\n", "")
		}},
		{"if_no_files_found_warn", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, "          if-no-files-found: error\n", "          if-no-files-found: warn\n")
		}},
		{"upload_name_without_sha", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, "name: canton-dx-release-"+exprOpen, "name: canton-dx-release-x"+exprOpen)
		}},
		{"upload_workspace_root", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, "          path: "+releaseStagePath+"\n", "          path: .\n")
		}},
		{"missing_persist_credentials_false", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, "          persist-credentials: false\n", "")
		}},
		{"persist_credentials_true", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, "          persist-credentials: false\n", "          persist-credentials: true\n")
		}},
		{"contents_write", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, "permissions:\n  contents: read\n", "permissions:\n  contents: write\n")
		}},
		{"id_token_write", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, "permissions:\n  contents: read\n", "permissions:\n  contents: read\n  id-token: write\n")
		}},
		{"job_level_permissions", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, "    timeout-minutes: 30\n", "    timeout-minutes: 30\n    permissions:\n      contents: write\n")
		}},
		{"pull_request_target_trigger", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, "on:\n  workflow_dispatch:\n", "on:\n  pull_request_target:\n  workflow_dispatch:\n")
		}},
		{"push_trigger", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, "on:\n  workflow_dispatch:\n", "on:\n  push:\n    tags: ['v*']\n  workflow_dispatch:\n")
		}},
		{"secret_reference", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, "          RELEASE_VERSION: "+exprOpen+" inputs.version }}", "          RELEASE_VERSION: "+exprOpen+" inputs.version }}\n          FOO: "+exprOpen+" secrets.FOO }}")
		}},
		{"inputs_in_run_script", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, `          echo "release version: $RELEASE_VERSION"`+"\n", `          echo "release version: `+exprOpen+" inputs.version }}"+`"`+"\n")
		}},
		{"input_not_via_env", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, "          RELEASE_VERSION: "+exprOpen+" inputs.version }}", "          OTHER_VERSION: "+exprOpen+" inputs.version }}")
		}},
		{"git_tag_step", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, "        run: go mod download\n", "        run: git tag v0.1.0\n")
		}},
		{"signing_step", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, "        run: go mod download\n", "        run: cosign sign-blob SHA256SUMS\n")
		}},
		{"gate_after_upload", func(t *testing.T, s string) string {
			// Swap the names of the gate and upload steps, which puts the
			// step found as the gate after the upload.
			s = replaceOnceRelease(t, s, "- name: "+releaseGateStep, "- name: TEMP GATE NAME")
			s = replaceOnceRelease(t, s, "- name: Upload release artifacts (this workflow run only)", "- name: "+releaseGateStep)
			return strings.Replace(s, "- name: TEMP GATE NAME", "- name: Upload release artifacts (this workflow run only)", 1)
		}},
		{"gate_missing_symlink_check", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, `links="$(find "$STAGE" -type l -print)"`, `links=""`)
		}},
		{"runner_context_in_job_env", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, "    timeout-minutes: 30\n", "    timeout-minutes: 30\n    env:\n      STAGE: "+releaseStagePath+"\n")
		}},
		{"runner_context_in_workflow_env", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, "  GOTELEMETRY: \"off\"\n", "  GOTELEMETRY: \"off\"\n  STAGE: "+releaseStagePath+"\n")
		}},
		{"stage_not_exported", func(t *testing.T, s string) string {
			return replaceOnceRelease(t, s, `echo "STAGE=${RUNNER_TEMP}/cdx-release-stage" >> "$GITHUB_ENV"`, `echo "STAGE=${GITHUB_WORKSPACE}/cdx-release-stage" >> "$GITHUB_ENV"`)
		}},
	}
	for _, tw := range twins {
		t.Run(tw.name, func(t *testing.T) {
			mutated := tw.mut(t, text)
			if mutated == text {
				t.Fatalf("twin %s did not change the workflow", tw.name)
			}
			probs := checkReleaseWorkflow(mutated)
			if len(probs) == 0 {
				t.Fatalf("planted twin %s was accepted", tw.name)
			}
			t.Logf("twin %s rejected: %s", tw.name, strings.Join(probs, "; "))
		})
	}
}
