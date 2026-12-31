// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// actionTestIdentity describes the runner identity seen by the Action script
// in the stubbed Action tests.
type actionTestIdentity struct {
	uid int
	gid int
}

// prepareActionTestIdentity returns the identity to expect from the Action.
// When the tests run as a non-root user, it changes nothing and the tests use
// that user's real identity.
//
// Some CI jobs, such as quickstart-verify, run tests as root inside a
// container. The Action correctly refuses root. In that case this helper
// first verifies that refusal with the real identity, before any identity
// stub exists, and then installs test-only stubs in stubDir. The id stub
// reports a synthetic non-root user. The stat stub maps directories owned by
// root to that same user, leaving other owners and all other stat queries
// unchanged. The stubs exist only in the test's temporary directory; the
// shipped Action is unchanged and has no way to bypass its root check.
func prepareActionTestIdentity(t *testing.T, script, stubDir string) actionTestIdentity {
	t.Helper()
	if os.Getuid() != 0 {
		return actionTestIdentity{uid: os.Getuid(), gid: os.Getgid()}
	}

	// Verify the real root refusal before installing any identity stub.
	probe := t.TempDir()
	dockerCalled := filepath.Join(probe, "docker-called")
	docker := "#!/usr/bin/env bash\n" +
		"touch " + strconv.Quote(dockerCalled) + "\n" +
		"exit 1\n"
	if err := os.WriteFile(filepath.Join(probe, "docker"), []byte(docker), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", script)
	cmd.Env = []string{
		"PATH=" + probe + ":" + os.Getenv("PATH"),
		"RUNNER_TEMP=" + probe,
		"CDX_SCENARIO=scenarios/main.scenario.yaml",
		"CDX_WORKDIR=" + probe,
	}
	out, err := cmd.CombinedOutput()
	exitErr, ok := err.(*exec.ExitError)
	if !ok || exitErr.ExitCode() != 4 || !strings.Contains(string(out), "refusing to run cdx container as root") {
		t.Fatalf("Action as root: err=%v out=%s; want exit 4 and root refusal", err, out)
	}
	if _, err := os.Stat(dockerCalled); !os.IsNotExist(err) {
		t.Fatalf("Action as root invoked docker or the probe is unreadable: %v", err)
	}

	realID, err := exec.LookPath("id")
	if err != nil {
		t.Fatal(err)
	}
	realStat, err := exec.LookPath("stat")
	if err != nil {
		t.Fatal(err)
	}

	const uid, gid = 1001, 1001
	idStub := fmt.Sprintf("#!/usr/bin/env bash\n"+
		"set -euo pipefail\n"+
		"case %q in\n"+
		"  -u) echo %d ;;\n"+
		"  -g) echo %d ;;\n"+
		"  *) exec %q \"$@\" ;;\n"+
		"esac\n", "$*", uid, gid, realID)
	statStub := fmt.Sprintf("#!/usr/bin/env bash\n"+
		"set -euo pipefail\n"+
		"if [[ $# -eq 3 && $1 == -c && $2 == %%u ]]; then\n"+
		"  owner=$(%q \"$@\")\n"+
		"  if [[ $owner == 0 ]]; then echo %d; else echo \"$owner\"; fi\n"+
		"else\n"+
		"  exec %q \"$@\"\n"+
		"fi\n", realStat, uid, realStat)
	if err := os.WriteFile(filepath.Join(stubDir, "id"), []byte(idStub), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stubDir, "stat"), []byte(statStub), 0o700); err != nil {
		t.Fatal(err)
	}
	return actionTestIdentity{uid: uid, gid: gid}
}
