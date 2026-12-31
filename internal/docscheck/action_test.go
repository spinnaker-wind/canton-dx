// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// TestRootActionYAMLHardening verifies that the root composite GitHub
// Action (action.yml) is valid YAML, uses no third-party actions, never
// interpolates ${{ inputs.* }} directly inside a shell run block, and
// defaults to the v0.3.0 GHCR tag with an optional digest override.
func TestRootActionYAMLHardening(t *testing.T) {
	root := filepath.Join("..", "..")
	raw, err := os.ReadFile(filepath.Join(root, "action.yml"))
	if err != nil {
		t.Fatalf("read action.yml: %v", err)
	}
	var doc struct {
		Name   string `yaml:"name"`
		Inputs map[string]struct {
			Default string `yaml:"default"`
		} `yaml:"inputs"`
		Runs struct {
			Using string `yaml:"using"`
			Steps []struct {
				Uses string            `yaml:"uses"`
				Run  string            `yaml:"run"`
				Env  map[string]string `yaml:"env"`
			} `yaml:"steps"`
		} `yaml:"runs"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse action.yml: %v", err)
	}
	if doc.Name == "" || doc.Runs.Using != "composite" || len(doc.Runs.Steps) == 0 {
		t.Fatalf("unexpected action.yml structure: name=%q using=%q steps=%d", doc.Name, doc.Runs.Using, len(doc.Runs.Steps))
	}
	if got := doc.Inputs["image"].Default; got != "ghcr.io/spinnaker-wind/canton-dx:v0.3.0" {
		t.Errorf("inputs.image default = %q, want ghcr.io/spinnaker-wind/canton-dx:v0.3.0", got)
	}
	if _, ok := doc.Inputs["digest"]; !ok {
		t.Errorf("inputs.digest override is missing")
	}
	for i, step := range doc.Runs.Steps {
		if step.Uses != "" {
			t.Errorf("step %d uses external action %q; root action.yml must not pull third-party actions", i, step.Uses)
		}
		if strings.Contains(step.Run, "${{") {
			t.Errorf("step %d interpolates GitHub expression directly inside run:; pass inputs via env: instead", i)
		}
	}
}

// TestActionRunScriptWithStubDocker tests actions/cdx/run.sh end to end
// using a stub docker executable on PATH: host-user mode (--user,
// -e HOME=/tmp, mode-0700 SDK dir under RUNNER_TEMP), default :v0.3.0
// ref, digest override, bad ref & path-escape rejection, exact version
// matching, and --sarif / --github-annotations pass-through.
func TestActionRunScriptWithStubDocker(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(root, "actions", "cdx", "run.sh")

	stubDir := t.TempDir()
	logFile := filepath.Join(stubDir, "docker.log")
	stubDocker := filepath.Join(stubDir, "docker")
	stubSrc := `#!/usr/bin/env bash
set -euo pipefail
echo "DOCKER: $*" >> "$STUB_DOCKER_LOG"
case "${1:-}" in
  pull) exit 0 ;;
  run)
    for arg in "$@"; do
      if [[ "$arg" == "version" ]]; then
        echo "${STUB_CDX_VERSION:-cdx 0.3.0 (sdk pin 3.7.4, dpm pin 1.1.3)}"
        exit 0
      fi
    done
    exit 0
    ;;
esac
exit 0
`
	if err := os.WriteFile(stubDocker, []byte(stubSrc), 0o700); err != nil {
		t.Fatal(err)
	}

	wantUser := fmt.Sprintf("--user %d:%d", os.Getuid(), os.Getgid())

	runAction := func(workdir string, runnerTemp string, extraEnv map[string]string) (int, string, string) {
		_ = os.Remove(logFile)
		ghOut := filepath.Join(t.TempDir(), "gh_out")
		cmd := exec.Command("bash", script)
		env := []string{
			"PATH=" + stubDir + ":" + os.Getenv("PATH"),
			"STUB_DOCKER_LOG=" + logFile,
			"GITHUB_OUTPUT=" + ghOut,
			"RUNNER_TEMP=" + runnerTemp,
			"CDX_SCENARIO=scenarios/main.scenario.yaml",
			"CDX_WORKDIR=" + workdir,
		}
		for k, v := range extraEnv {
			env = append(env, k+"="+v)
		}
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		rc := 0
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				rc = ee.ExitCode()
			} else {
				t.Fatalf("exec error: %v", err)
			}
		}
		logged, _ := os.ReadFile(logFile)
		return rc, string(out), string(logged)
	}

	// 1. Default image ref (:v0.3.0) + host-user mode + SARIF + annotations.
	wd := t.TempDir()
	rt := t.TempDir()
	rc, out, logged := runAction(wd, rt, map[string]string{
		"CDX_SARIF":          "out/results.sarif",
		"CDX_JUNIT":          "out/junit.xml",
		"CDX_REPORT":         "out/report.json",
		"CDX_GH_ANNOTATIONS": "true",
	})
	if rc != 0 {
		t.Fatalf("default run failed (rc=%d):\n%s", rc, out)
	}
	if !strings.Contains(logged, "DOCKER: pull ghcr.io/spinnaker-wind/canton-dx:v0.3.0") {
		t.Errorf("expected pull of default :v0.3.0 image, got:\n%s", logged)
	}
	// Every docker run must pass --user <uid>:<gid>.
	for _, line := range strings.Split(strings.TrimSpace(logged), "\n") {
		if strings.HasPrefix(line, "DOCKER: run ") && !strings.Contains(line, wantUser) {
			t.Errorf("docker run missing %q: %s", wantUser, line)
		}
	}
	if !strings.Contains(logged, "-e HOME=/tmp") {
		t.Errorf("cdx test docker run missing -e HOME=/tmp:\n%s", logged)
	}
	wantSDKDir := filepath.Join(rt, "canton-dx-dpm")
	if fi, err := os.Stat(wantSDKDir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("SDK dir %s: err=%v mode=%v, want 0700", wantSDKDir, err, fi)
	}
	if !strings.Contains(logged, "-v "+wantSDKDir+":/var/lib/cdx/.dpm") {
		t.Errorf("expected bind-mount of %s, got:\n%s", wantSDKDir, logged)
	}
	if !strings.Contains(logged, "--sarif out/results.sarif") || !strings.Contains(logged, "--github-annotations") {
		t.Errorf("expected --sarif and --github-annotations in docker run args, got:\n%s", logged)
	}

	// 2. Digest override works.
	dig := "sha256:" + strings.Repeat("a", 64)
	rc, out, logged = runAction(t.TempDir(), t.TempDir(), map[string]string{"CDX_DIGEST": dig})
	if rc != 0 {
		t.Fatalf("digest override failed (rc=%d):\n%s", rc, out)
	}
	if !strings.Contains(logged, "DOCKER: pull ghcr.io/spinnaker-wind/canton-dx:v0.3.0@"+dig) {
		t.Errorf("expected digest-pinned pull, got:\n%s", logged)
	}

	// 3. Bad refs and bad/escaping paths are rejected with exit 4.
	escDir := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(escDir, "linkout")); err != nil {
		t.Fatal(err)
	}
	for name, env := range map[string]map[string]string{
		"latest tag":       {"CDX_IMAGE": "ghcr.io/spinnaker-wind/canton-dx:latest"},
		"other registry":   {"CDX_IMAGE": "evil.example/canton-dx:v0.3.0"},
		"malformed digest": {"CDX_DIGEST": "sha256:nothex"},
		"abs report path":  {"CDX_REPORT": "/tmp/evil.json"},
		"dotdot sarif":     {"CDX_SARIF": "../evil.sarif"},
		"symlink escape":   {"CDX_SARIF": "linkout/evil.sarif"},
	} {
		if rc, out, _ := runAction(escDir, t.TempDir(), env); rc != 4 {
			t.Errorf("%s: rc=%d, want 4; out=%s", name, rc, out)
		}
	}

	// 4. Version mismatch (both 0.2.1 and prefix 0.3.0-rc1 / 0.3.01) fails with exit 2.
	for _, badVer := range []string{
		"cdx 0.2.1 (sdk pin 3.7.4, dpm pin 1.1.3)",
		"cdx 0.3.0-rc1 (sdk pin 3.7.4, dpm pin 1.1.3)",
		"cdx 0.3.01 (sdk pin 3.7.4, dpm pin 1.1.3)",
	} {
		rc, out, _ = runAction(t.TempDir(), t.TempDir(), map[string]string{"STUB_CDX_VERSION": badVer})
		if rc != 2 || !strings.Contains(out, "version mismatch") {
			t.Errorf("version %q: rc=%d out=%q, want rc=2 + 'version mismatch'", badVer, rc, out)
		}
	}
}
