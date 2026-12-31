// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && (amd64 || arm64)

package confine

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

// TestApplyErrNamesStage: when a confined start is refused, the helper's
// APPLY-FAILED line names the stage that refused it and the cause, and lists
// the descriptor table. The production binary prints only the fixed line V7;
// this is the diagnostic twin used by the tests. Each refusing case hands the
// helper one descriptor above 2 that the inherited-descriptor check must
// refuse (design note 14.6, leftover R3-7), which also shows that cleaning
// the harness descriptors does not weaken that rule for a descriptor a child
// is given on purpose.
func TestApplyErrNamesStage(t *testing.T) {
	dir := t.TempDir()
	wf, err := os.OpenFile(dir+"/writable", os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = wf.Close() }()
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pr.Close() }()
	defer func() { _ = pw.Close() }()
	// SOCK_CLOEXEC: the socket pair is created in THIS test process. The
	// harness-descriptor cleanup (markInheritedCloexec) runs only once per
	// test process, so a descriptor created after that first run would be
	// inherited by the helper unless it is close-on-exec from birth. Without
	// the flag the second and later runs of this test (-count>1, or a run
	// after another test that already started a helper) leaked both ends
	// into the helper, which then refused descriptor 9 or 10 as a socket
	// (independent security review S10 follow-up LOW-1).
	sp, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	s0, s1 := os.NewFile(uintptr(sp[0]), "sock0"), os.NewFile(uintptr(sp[1]), "sock1")
	defer func() { _ = s0.Close() }()
	defer func() { _ = s1.Close() }()
	// Every other descriptor this test creates is close-on-exec as well: the
	// files opened by package os and the pipe made by os.Pipe already are,
	// and this makes the rule explicit for the pipe ends.
	for _, f := range []*os.File{wf, pr, pw} {
		syscall.CloseOnExec(int(f.Fd()))
	}

	run := func(give *os.File) (string, int) {
		markInheritedCloexec()
		cmd := exec.Command(helper(t), "confined", "verify")
		cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
		cmd.ExtraFiles = []*os.File{give}
		out, _ := cmd.Output()
		return string(out), cmd.ProcessState.ExitCode()
	}

	cases := []struct {
		name string
		give *os.File
		want string
	}{
		{"writable file", wf, "APPLY-FAILED Failed: inherited descriptors: descriptor 3 is open for writing"},
		{"pipe write end", pw, "APPLY-FAILED Failed: inherited descriptors: descriptor 3 is open for writing"},
		{"socket", s0, "APPLY-FAILED Failed: inherited descriptors: descriptor 3 is a socket"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, code := run(c.give)
			if !strings.HasPrefix(got, c.want+"\n") {
				t.Errorf("stdout %q, want prefix %q", got, c.want)
			}
			if !strings.Contains(got, "\nFD 3 -> ") {
				t.Errorf("stdout %q does not list descriptor 3", got)
			}
			if code != 3 {
				t.Errorf("exit %d, want 3", code)
			}
		})
	}

	// A read-only descriptor above 2 is accepted, and the success path prints
	// no APPLY-FAILED line.
	rf, err := os.Open(dir + "/writable")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rf.Close() }()
	if got, code := run(rf); strings.TrimSpace(got) != "VERIFY-OK" || code != 0 {
		t.Errorf("read-only extra descriptor: stdout %q exit %d, want VERIFY-OK and 0", got, code)
	}
}
