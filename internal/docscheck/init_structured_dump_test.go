// Copyright 2027 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestInitStructuredCheckDumpsFailedSecondReport runs step_init_structured_check
// with stubbed commands. A failed check must print the second report when it
// differs from the first, while identical reports are printed only once.
func TestInitStructuredCheckDumpsFailedSecondReport(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ci.sh requires a Unix shell")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	// dump is the later, active definition of live_check_dump.
	dump := ciFunction(t, "live_check_dump", 1)
	step := ciFunction(t, "step_init_structured_check", 0)
	cases := []struct {
		name       string
		first      string
		second     string
		failSecond bool
		wantSecond bool
	}{
		{name: "success identical", first: "REPORT-ONE", second: "REPORT-ONE"},
		{name: "second run fails with identical report", first: "REPORT-ONE", second: "REPORT-ONE", failSecond: true},
		{name: "different reports", first: "REPORT-ONE", second: "REPORT-TWO", wantSecond: true},
		{name: "first report missing", second: "REPORT-TWO", wantSecond: true},
		{name: "second report missing", first: "REPORT-ONE", failSecond: true},
	}
	// scenario satisfies every text check that step_init_structured_check makes.
	scenario := strings.Join([]string{
		"side: QBuyQ",
		"  terms:",
		"  tag: QCircleQ",
		"  - id: create-invoice",
		"  contract: Q$create-invoice.created[Structured:Invoice]Q",
		"  template: Q#init-structured-fields:Structured:OrderQ",
		"",
	}, "\n")
	scenario = strings.ReplaceAll(scenario, "Q", "\"")
	stubs := `set -euo pipefail
live_check_setup() { LIVE_WORK="$TEST_DIR"; LIVE_PROJ="$TEST_DIR"; }
live_check_fixture() { :; }
fake_cdx() {
  local out="generated.scenario.yaml" template=""
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --out) out="$2"; shift 2 ;;
      --template) template="$2"; shift 2 ;;
      *) shift ;;
    esac
  done
  if [[ "$template" == "Structured:Missing" ]]; then
    printf '%s\n' 'cdx: init: darinit: invalid template selection: template "Structured:Missing" was not found in the DAR' >&2
    return 4
  fi
  if [[ "$template" == "Structured:Invoice" ]]; then
    cat > "$out" <<'EOF'
parties:
  - Auditor
  - Reviewer
  - Outsider
steps:
  - id: create-invoice
    create:
      template: "#init-structured-fields:Structured:Invoice"
    expect:
      visible:
        Auditor: ["Structured:Invoice"]
      not_visible:
        Outsider: ["Structured:Invoice"]
EOF
    return 0
  fi
  cp "$TEST_DIR/scenario.txt" "$out"
}
LIVE_BIN=fake_cdx
live_check_test() {
  LIVE_RC=0
  local report="$FIRST"
  if [[ "$2" == */r2 ]]; then
    report="$SECOND"
    if [[ "$FAIL_SECOND" == 1 ]]; then LIVE_RC=1; fi
  fi
  if [[ "$4" == invoice-false.scenario.yaml ]]; then LIVE_RC=1; fi
  if [[ -n "$report" ]]; then printf '%s\n' "$report" > "$2.json"; fi
}
live_assert_report() { [[ -f "$2" ]]; }
live_check_cleanup() { :; }
log() { printf '%s\n' "$*" >&2; }
die() { printf '%s\n' "$*" >&2; exit 1; }
`
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			dist := filepath.Join(dir, ".daml", "dist")
			if err := os.MkdirAll(dist, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dist, "init-structured-fields-test.dar"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "scenario.txt"), []byte(scenario), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "-c", stubs+initStructuredCleanupHelpers(t)+dump+step+"step_init_structured_check\n")
			fail := "0"
			if c.failSecond {
				fail = "1"
			}
			cmd.Env = append(os.Environ(), "TEST_DIR="+dir, "FIRST="+c.first, "SECOND="+c.second, "FAIL_SECOND="+fail, "INIT_STRUCTURED_REL=unused")
			out, err := cmd.CombinedOutput()
			wantFail := c.failSecond || c.first != c.second
			if (err != nil) != wantFail {
				t.Fatalf("error = %v, want failure %v; output:\n%s", err, wantFail, out)
			}
			// Each dump starts with a header naming the report file.
			for i, report := range []string{c.first, c.second} {
				header := fmt.Sprintf("----- init-structured-check: r%d.json -----", i+1)
				want := report != "" && (i == 0 || c.wantSecond)
				if got := strings.Contains(string(out), header); got != want {
					t.Errorf("dump of r%d.json = %v, want %v; output:\n%s", i+1, got, want, out)
				}
			}
		})
	}
}

// initStructuredCleanupHelpers extracts the cleanup handlers that
// step_init_structured_check installs before it creates its temporary directory.
func initStructuredCleanupHelpers(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	for _, name := range []string{"init_structured_restore_exit", "init_structured_exit", "init_structured_install_exit"} {
		b.WriteString(ciFunction(t, name, 0))
	}
	return b.String()
}

// TestInitStructuredCheckCleanupAndUnknownTemplate runs the real active
// fixture function with a stubbed dpm and cdx. Every exit path must remove the
// temporary directory and preserve an earlier exit handler. The
// unknown-template case must also reject a dangling symbolic link and an
// unexpected error message.
func TestInitStructuredCheckCleanupAndUnknownTemplate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ci.sh requires a Unix shell")
	}
	dump := ciFunction(t, "live_check_dump", 1)
	fixture := ciFunction(t, "live_check_fixture", 1)
	cleanup := ciFunction(t, "live_check_cleanup", 1)
	step := ciFunction(t, "step_init_structured_check", 0)
	// scenario satisfies every text check in the default part of the step.
	scenario := strings.ReplaceAll(strings.Join([]string{
		"side: QBuyQ",
		"  terms:",
		"  tag: QCircleQ",
		"  - id: create-invoice",
		"  contract: Q$create-invoice.created[Structured:Invoice]Q",
		"  template: Q#init-structured-fields:Structured:OrderQ",
		"",
	}, "\n"), "Q", "\"")
	cases := []struct {
		mode     string
		wantFail bool
		wantLog  string
	}{
		{mode: "ok", wantLog: "reported the expected unknown-template error"},
		{mode: "build-fail", wantFail: true, wantLog: "dpm build failed"},
		{mode: "crash", wantFail: true},
		{mode: "term", wantFail: true},
		{mode: "symlink", wantFail: true, wantLog: "wrote missing.scenario.yaml"},
		{mode: "wrong-error", wantFail: true, wantLog: "did not report the expected unknown-template error"},
	}
	stubs := `set -euo pipefail
live_check_setup() { LIVE_DPM=fake_dpm; }

base_fake_cdx() {
  local out="generated.scenario.yaml" template=""
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --out) out="$2"; shift 2 ;;
      --template) template="$2"; shift 2 ;;
      *) shift ;;
    esac
  done
  if [[ "$template" == "Structured:Missing" ]]; then
    printf '%s\n' 'cdx: init: darinit: invalid template selection: template "Structured:Missing" was not found in the DAR' >&2
    return 4
  fi
  if [[ "$template" == "Structured:Invoice" ]]; then
    cat > "$out" <<'EOF'
parties:
  - Auditor
  - Reviewer
  - Outsider
steps:
  - id: create-invoice
    create:
      template: "#init-structured-fields:Structured:Invoice"
    expect:
      visible:
        Auditor: ["Structured:Invoice"]
      not_visible:
        Outsider: ["Structured:Invoice"]
EOF
    return 0
  fi
  cp "$TEST_DIR/scenario.txt" "$out"
}
fake_cdx() {
  local rc=0
  base_fake_cdx "$@" 2>"$TEST_DIR/fake-stderr" || rc=$?
  if [[ "$MODE" == wrong-error && "$rc" -ne 0 ]]; then
    echo "a different error" >&2
  else
    cat "$TEST_DIR/fake-stderr" >&2
  fi
  if [[ "$rc" -ne 0 && "$MODE" == symlink ]]; then
    ln -s "$TEST_DIR/absent" "$LIVE_PROJ/missing.scenario.yaml"
  fi
  if [[ "$MODE" == crash ]]; then return 9; fi
  if [[ "$MODE" == term ]]; then kill -TERM $$; fi
  return "$rc"
}
fake_dpm() {
  printf '%s\n' "$LIVE_WORK" > "$TEST_DIR/work-path"
  [[ "$MODE" != build-fail ]] || return 1
  mkdir -p .daml/dist
  touch .daml/dist/init-structured-fields-test.dar
}
trap 'echo "previous exit handler"' EXIT
LIVE_BIN=fake_cdx
live_check_test() {
  LIVE_RC=0
  local report="$FIRST"
  if [[ "$2" == */r2 ]]; then
    report="$SECOND"
    if [[ "$FAIL_SECOND" == 1 ]]; then LIVE_RC=1; fi
  fi
  if [[ "$4" == invoice-false.scenario.yaml ]]; then LIVE_RC=1; fi
  if [[ -n "$report" ]]; then printf '%s\n' "$report" > "$2.json"; fi
}
live_assert_report() { [[ -f "$2" ]]; }

log() { printf '%s\n' "$*" >&2; }
die() { printf '%s\n' "$*" >&2; exit 1; }
`
	for _, c := range cases {
		t.Run(c.mode, func(t *testing.T) {
			dir := t.TempDir()
			tmp := filepath.Join(dir, "tmp")
			if err := os.MkdirAll(filepath.Join(dir, "fixture"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(tmp, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "scenario.txt"), []byte(scenario), 0o644); err != nil {
				t.Fatal(err)
			}
			// The trailing command checks that a successful step restores the
			// previous exit handler before later CI steps run.
			after := "\nif [[ $(trap -p EXIT) != *'previous exit handler'* ]]; then echo 'previous exit handler was not restored'; exit 99; fi\n"
			cmd := exec.Command("bash", "-c", stubs+initStructuredCleanupHelpers(t)+fixture+cleanup+dump+step+"step_init_structured_check"+after)
			cmd.Env = append(os.Environ(), "TEST_DIR="+dir, "ROOT="+dir, "RUNNER_TEMP="+tmp,
				"FIRST=REPORT", "SECOND=REPORT", "FAIL_SECOND=0", "INIT_STRUCTURED_REL=fixture", "MODE="+c.mode)
			out, err := cmd.CombinedOutput()
			if (err != nil) != c.wantFail {
				t.Fatalf("error = %v, want failure %v; output:\n%s", err, c.wantFail, out)
			}
			if !strings.Contains(string(out), c.wantLog) {
				t.Errorf("output does not contain %q:\n%s", c.wantLog, out)
			}
			if got := strings.Count(string(out), "previous exit handler"); got != 1 {
				t.Errorf("previous exit handler ran %d times, want 1:\n%s", got, out)
			}
			work, readErr := os.ReadFile(filepath.Join(dir, "work-path"))
			if readErr != nil || strings.TrimSpace(string(work)) == "" {
				t.Fatalf("fixture did not record its temporary directory: %v\n%s", readErr, out)
			}
			left, readErr := os.ReadDir(tmp)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if len(left) != 0 {
				t.Errorf("temporary directory remains: %s\n%s", work, out)
			}
		})
	}
}
