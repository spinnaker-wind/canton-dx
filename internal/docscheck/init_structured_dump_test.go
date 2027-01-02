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
    printf '%s\n' 'unknown template' >&2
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
			cmd := exec.Command("bash", "-c", stubs+dump+step+"step_init_structured_check\n")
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
