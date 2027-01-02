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
// defaults to the v0.4.0 GHCR tag with an optional digest override.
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
	if got := doc.Inputs["image"].Default; got != "ghcr.io/spinnaker-wind/canton-dx:v0.4.0" {
		t.Errorf("inputs.image default = %q, want ghcr.io/spinnaker-wind/canton-dx:v0.4.0", got)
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
// -e HOME=/tmp, mode-0700 SDK dir under RUNNER_TEMP), default :v0.4.0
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
        echo "${STUB_CDX_VERSION:-cdx 0.4.0 (sdk pin 3.7.4, dpm pin 1.1.3)}"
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

	identity := prepareActionTestIdentity(t, script, stubDir)
	wantUser := fmt.Sprintf("--user %d:%d", identity.uid, identity.gid)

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

	// 1. Default image ref (:v0.4.0) + host-user mode + SARIF + annotations.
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
	if !strings.Contains(logged, "DOCKER: pull ghcr.io/spinnaker-wind/canton-dx:v0.4.0") {
		t.Errorf("expected pull of default :v0.4.0 image, got:\n%s", logged)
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
	if !strings.Contains(logged, "DOCKER: pull ghcr.io/spinnaker-wind/canton-dx:v0.4.0@"+dig) {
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
		"other registry":   {"CDX_IMAGE": "evil.example/canton-dx:v0.4.0"},
		"malformed digest": {"CDX_DIGEST": "sha256:nothex"},
		"abs report path":  {"CDX_REPORT": "/tmp/evil.json"},
		"dotdot sarif":     {"CDX_SARIF": "../evil.sarif"},
		"symlink escape":   {"CDX_SARIF": "linkout/evil.sarif"},
	} {
		if rc, out, _ := runAction(escDir, t.TempDir(), env); rc != 4 {
			t.Errorf("%s: rc=%d, want 4; out=%s", name, rc, out)
		}
	}

	// 4. Version mismatch (both 0.2.1 and prefix 0.4.0-rc1 / 0.4.01) fails with exit 2.
	for _, badVer := range []string{
		"cdx 0.2.1 (sdk pin 3.7.4, dpm pin 1.1.3)",
		"cdx 0.4.0-rc1 (sdk pin 3.7.4, dpm pin 1.1.3)",
		"cdx 0.4.01 (sdk pin 3.7.4, dpm pin 1.1.3)",
	} {
		rc, out, _ = runAction(t.TempDir(), t.TempDir(), map[string]string{"STUB_CDX_VERSION": badVer})
		if rc != 2 || !strings.Contains(out, "version mismatch") {
			t.Errorf("version %q: rc=%d out=%q, want rc=2 + 'version mismatch'", badVer, rc, out)
		}
	}
}

// TestActionSDKDirIsNotChmodded checks that actions/cdx/run.sh creates a
// missing SDK directory with mode 0700, reuses an existing private directory
// owned by the runner user without changing its mode, and refuses an existing
// directory that is group- or world-accessible or a symbolic link, leaving
// its mode unchanged.
func TestActionSDKDirIsNotChmodded(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(root, "actions", "cdx", "run.sh")
	stubDir := t.TempDir()
	stub := "#!/usr/bin/env bash\ncase \"${1:-}\" in\n  run)\n    for arg in \"$@\"; do\n      if [[ \"$arg\" == \"version\" ]]; then echo \"cdx 0.4.0 (sdk pin 3.7.4, dpm pin 1.1.3)\"; fi\n    done ;;\nesac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(stubDir, "docker"), []byte(stub), 0o700); err != nil {
		t.Fatal(err)
	}
	prepareActionTestIdentity(t, script, stubDir)
	run := func(sdk string) (int, string) {
		wd := t.TempDir()
		if err := os.MkdirAll(filepath.Join(wd, "scenarios"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(wd, "scenarios", "main.scenario.yaml"), []byte("version: 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("bash", script)
		cmd.Env = []string{
			"PATH=" + stubDir + ":" + os.Getenv("PATH"),
			"RUNNER_TEMP=" + t.TempDir(),
			"CDX_SCENARIO=scenarios/main.scenario.yaml",
			"CDX_WORKDIR=" + wd,
			"CDX_SDK_DIR=" + sdk,
		}
		out, err := cmd.CombinedOutput()
		rc := 0
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				rc = ee.ExitCode()
			} else {
				t.Fatalf("exec error: %v", err)
			}
		}
		return rc, string(out)
	}
	mode := func(p string) os.FileMode {
		fi, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		return fi.Mode().Perm()
	}

	// Missing directory: created with mode 0700.
	created := filepath.Join(t.TempDir(), "new-sdk")
	if rc, out := run(created); rc != 0 {
		t.Fatalf("new SDK dir: rc=%d out=%s", rc, out)
	}
	if m := mode(created); m != 0o700 {
		t.Errorf("new SDK dir mode=%o, want 0700", m)
	}

	// Existing private directory with mode 0500: accepted, mode unchanged.
	private := filepath.Join(t.TempDir(), "private-sdk")
	if err := os.Mkdir(private, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(private, 0o500); err != nil {
		t.Fatal(err)
	}
	if rc, out := run(private); rc != 0 {
		t.Fatalf("existing private SDK dir: rc=%d out=%s", rc, out)
	}
	if m := mode(private); m != 0o500 {
		t.Errorf("existing private SDK dir mode changed to %o, want 0500", m)
	}

	// Existing directory with mode 0755: refused, mode unchanged.
	shared := filepath.Join(t.TempDir(), "shared-sdk")
	if err := os.Mkdir(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	if rc, out := run(shared); rc != 4 || !strings.Contains(out, "must be private") {
		t.Errorf("shared SDK dir: rc=%d out=%s, want rc=4", rc, out)
	}
	if m := mode(shared); m != 0o755 {
		t.Errorf("shared SDK dir mode changed to %o, want 0755", m)
	}

	// Symbolic link to a private directory: refused.
	target := filepath.Join(t.TempDir(), "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link-sdk")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if rc, out := run(link); rc != 4 {
		t.Errorf("symlink SDK dir: rc=%d out=%s, want rc=4", rc, out)
	}
}
