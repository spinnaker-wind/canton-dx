// Copyright 2026 The canton-dx Authors
//go:build linux

// SPDX-License-Identifier: Apache-2.0

package main

// Checks, from outside, that the real "cdx mcp" server is non-dumpable and
// has core dumps disabled after confine.Apply (M6 slice S3; ADR 0012
// section 7, decision A3), and the replacement of the descriptor scans that
// the same change makes impossible for a test that is not root.
//
// Why the descriptor scans change. A process that is not dumpable has its
// /proc/<pid>/fd directory owned by root with mode dr-x------, and opening
// its /proc/<pid>/fdinfo entries needs ptrace read access, which the kernel
// refuses to another process of the same user. So a test that is not root
// can no longer list or read the descriptors of the live server through
// /proc. Before M6-S3, TestMcpProcessConfined and the socket-descriptor
// checks read /proc/<pid>/fd of the server for three claims:
//
//  1. no descriptor of the server is a socket;
//  2. every descriptor above 2 is anon_inode:[eventpoll], anon_inode:[eventfd]
//     or open read-only;
//  3. (as a side effect) the descriptor table could be read at all.
//
// Claim 3 is replaced by the non-dumpable assertions below, which are only
// true if Apply ran its new step. Claims 1 and 2 rest on two rules that are
// still checked directly, without reading the server's descriptors:
//
//   - At start, before the filter is installed, confine.Apply refuses a
//     descriptor above 2 that is a socket or is open for writing (design
//     note 14.6). requireInheritedSocketRefused starts the real "cdx mcp"
//     with an inherited socket as descriptor 3 and requires the refusal
//     (exit 2, line V7, nothing on stdout). The in-package tests of
//     internal/confine cover the writable-descriptor and socket cases of
//     that check, with their failing twins.
//   - After the install, the filter kills the process on socket, socketpair,
//     connect, bind, accept and the other socket calls, and on fcntl
//     F_DUPFD, so the server can neither create a socket nor duplicate a
//     descriptor it has. TestKernelDeniedProcess (internal/confine) proves
//     those deaths by SIGSYS on the production filter.
//
// A descriptor that the rules allow at start stays as it was, so the two
// rules together still exclude a socket or a writable descriptor above 2
// while the server runs. When the test runs as root, /proc/<pid>/fd can
// still be read, and the original scans run unchanged as well.

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/mcpserver"
)

// procFileOwner returns the owner uid of a file below /proc/<pid>.
func procFileOwner(t *testing.T, path string) uint32 {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return fi.Sys().(*syscall.Stat_t).Uid
}

// requireServerNonDumpable asserts that the live server pid is not dumpable,
// has RLIMIT_CORE 0/0, and carries the seccomp filter with no_new_privs.
// When the test is not root it also asserts that /proc/<pid>/fd cannot be
// listed (permission denied), which is the visible effect of the
// non-dumpable flag on the descriptor directory. It returns true when the
// caller can still scan /proc/<pid>/fd itself (the test runs as root).
func requireServerNonDumpable(t *testing.T, pid int) (fdVisible bool) {
	t.Helper()
	base := "/proc/" + strconv.Itoa(pid)
	if os.Geteuid() != 0 {
		if owner := procFileOwner(t, base+"/stat"); owner != 0 {
			t.Errorf("owner of %s/stat is %d, want 0 (server not dumpable)", base, owner)
		}
	} else {
		t.Logf("running as root: the owner of %s/stat cannot show the dumpable flag; the descriptor scan runs instead", base)
	}
	b, err := os.ReadFile(base + "/limits")
	if err != nil {
		t.Fatalf("read %s/limits: %v", base, err)
	}
	found := false
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "Max core file size"); ok {
			found = true
			if f := strings.Fields(v); len(f) < 2 || f[0] != "0" || f[1] != "0" {
				t.Errorf("%s/limits: Max core file size %q, want soft 0 hard 0", base, strings.TrimSpace(v))
			}
		}
	}
	if !found {
		t.Errorf("%s/limits has no Max core file size line", base)
	}
	st := procStatusFields(t, base+"/status")
	if st["Seccomp"] != "2" || st["NoNewPrivs"] != "1" {
		t.Errorf("%s/status: Seccomp %q NoNewPrivs %q, want 2 and 1", base, st["Seccomp"], st["NoNewPrivs"])
	}
	_, err = os.ReadDir(base + "/fd")
	switch {
	case os.Geteuid() == 0:
		if err != nil {
			t.Errorf("root: list %s/fd: %v", base, err)
		}
		return true
	case err == nil:
		t.Errorf("%s/fd could be listed by the same user; a non-dumpable server hides it", base)
	case !errors.Is(err, fs.ErrPermission):
		t.Errorf("list %s/fd: %v, want permission denied", base, err)
	}
	return false
}

// requireInheritedSocketRefused starts the real "cdx mcp" with one end of a
// Unix socket pair inherited as descriptor 3 and requires that it refuses to
// start: exit 2, exactly line V7 on stderr, nothing on stdout. This is the
// start-up rule that keeps a socket from being held by the server, and it is
// checked on the real binary without reading its descriptors.
func requireInheritedSocketRefused(t *testing.T) {
	t.Helper()
	sp, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	s0, s1 := os.NewFile(uintptr(sp[0]), "sock0"), os.NewFile(uintptr(sp[1]), "sock1")
	defer func() { _ = s0.Close() }()
	defer func() { _ = s1.Close() }()
	markInheritedCloexec()
	cmd := exec.Command(procBinary(t), "mcp", "--workspace", t.TempDir())
	cmd.Env = []string{}
	cmd.ExtraFiles = []*os.File{s0}
	cmd.Stdin = strings.NewReader("")
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err = cmd.Run()
	code := -1
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	if code != 2 || se.String() != mcpserver.LineV7+"\n" || so.Len() != 0 {
		t.Errorf("inherited socket: exit %d, stderr %q, stdout %q; want exit 2, exactly V7, empty stdout", code, se.String(), so.String())
	}
}

// procStatusFields reads the named fields of a /proc status file (nil when
// it cannot be read). It is the linux-wide twin of statusFields, which is
// built for linux/amd64 and linux/arm64.
func procStatusFields(t *testing.T, path string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok {
			out[k] = strings.TrimSpace(v)
		}
	}
	return out
}
