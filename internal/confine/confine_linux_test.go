// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package confine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeProc builds a /proc/self/fd and /proc/self/fdinfo look-alike in a
// temporary directory: one symlink per descriptor with the given target and
// one fdinfo file with the given flags line.
type fakeFd struct {
	n      string
	target string
	flags  string // octal text, "" for no fdinfo file
}

func fakeProc(t *testing.T, fds []fakeFd) (fdDir, infoDir string) {
	t.Helper()
	root := t.TempDir()
	fdDir, infoDir = filepath.Join(root, "fd"), filepath.Join(root, "fdinfo")
	for _, d := range []string{fdDir, infoDir} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range fds {
		if err := os.Symlink(f.target, filepath.Join(fdDir, f.n)); err != nil {
			t.Fatal(err)
		}
		if f.flags != "" {
			body := "pos:\t0\nflags:\t" + f.flags + "\nmnt_id:\t1\n"
			if err := os.WriteFile(filepath.Join(infoDir, f.n), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return fdDir, infoDir
}

// TestCheckDescriptors tries every rule of the inherited-descriptor check
// (design note 14.6, leftover R3-7): the accepted descriptors and one planted
// failing twin of each refusal.
func TestCheckDescriptors(t *testing.T) {
	cases := []struct {
		name string
		fds  []fakeFd
		bad  string // substring of the error, "" = accepted
	}{
		{"none above 2", nil, ""},
		{"descriptors 0 to 2 are the client's", []fakeFd{{"0", "pipe:[1]", ""}, {"1", "pipe:[2]", ""}, {"2", "/dev/null", ""}}, ""},
		{"the runtime's epoll and eventfd", []fakeFd{{"3", "anon_inode:[eventpoll]", "02000002"}, {"4", "anon_inode:[eventfd]", "02004002"}}, ""},
		{"a read-only directory (the workspace pin)", []fakeFd{{"5", "/work/space", "02100000"}}, ""},
		{"a read-only file", []fakeFd{{"5", "/etc/hostname", "02000000"}}, ""},
		{"a socket", []fakeFd{{"7", "socket:[12345]", "02000002"}}, "is a socket"},
		{"a writable file", []fakeFd{{"8", "/tmp/out.log", "02000001"}}, "open for writing"},
		{"a read-write file", []fakeFd{{"8", "/tmp/out.log", "02000002"}}, "open for writing"},
		{"an append-only file", []fakeFd{{"8", "/tmp/out.log", "02002001"}}, "open for writing"},
		{"an inherited writable pipe", []fakeFd{{"9", "pipe:[77]", "02000001"}}, "open for writing"},
		{"io_uring", []fakeFd{{"6", "anon_inode:[io_uring]", "02000002"}}, "unexpected anonymous inode"},
		{"a timerfd", []fakeFd{{"6", "anon_inode:[timerfd]", "02000002"}}, "unexpected anonymous inode"},
		{"no flags line", []fakeFd{{"6", "/etc/hostname", "garbage"}}, "no flags line"},
	}
	for _, c := range cases {
		fdDir, infoDir := fakeProc(t, c.fds)
		// "garbage" is written as the flags value; replace the body for that case.
		if c.name == "no flags line" {
			if err := os.WriteFile(filepath.Join(infoDir, "6"), []byte("pos:\t0\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		err := checkDescriptorsIn(fdDir, infoDir)
		switch {
		case c.bad == "" && err != nil:
			t.Errorf("%s: refused: %v", c.name, err)
		case c.bad != "" && (err == nil || !strings.Contains(err.Error(), c.bad)):
			t.Errorf("%s: error %v, want one containing %q", c.name, err, c.bad)
		}
	}
	if err := checkDescriptorsIn(filepath.Join(t.TempDir(), "missing"), "x"); err == nil {
		t.Error("an unreadable descriptor directory was accepted")
	}
}

// TestCheckDescriptorsReal runs the check on the test process itself: the
// real /proc. The test binary has the descriptors of go test (a pipe or file
// for output) and the runtime's, none of them writable above 2 except
// possibly a coverage or log file, so only the machinery is checked here: no
// error text names a parse problem.
func TestCheckDescriptorsReal(t *testing.T) {
	err := checkDescriptors()
	if err != nil && (strings.Contains(err.Error(), "no flags line") || strings.Contains(err.Error(), "is not a number")) {
		t.Errorf("the real /proc could not be parsed: %v", err)
	}
}

// TestFdinfoFlags pins the parser of the flags line.
func TestFdinfoFlags(t *testing.T) {
	for in, want := range map[string]int64{"pos:\t0\nflags:\t02100002\nmnt_id:\t1\n": 0o2100002, "flags: 0\n": 0, "flags:\t03\n": 3} {
		if got, ok := fdinfoFlags(in); !ok || got != want {
			t.Errorf("fdinfoFlags(%q) = %d, %v, want %d", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "pos: 0\n", "flags:\tzz\n"} {
		if _, ok := fdinfoFlags(in); ok {
			t.Errorf("fdinfoFlags(%q) accepted", in)
		}
	}
}

// TestStatusConfined and TestVerifyTasks try the read-back parser and its
// directory walk on fake status files: all confined, one thread missing the
// filter, one thread missing no_new_privs, no threads at all, an unreadable
// directory, and a thread that ended (no status file).
func TestStatusConfined(t *testing.T) {
	ok := "Name:\tx\nNoNewPrivs:\t1\nSeccomp:\t2\nSeccomp_filters:\t1\n"
	if err := statusConfined(ok); err != nil {
		t.Errorf("confined status refused: %v", err)
	}
	for name, s := range map[string]string{
		"no seccomp":     "NoNewPrivs:\t1\nSeccomp:\t0\n",
		"strict mode":    "NoNewPrivs:\t1\nSeccomp:\t1\n",
		"no nnp":         "NoNewPrivs:\t0\nSeccomp:\t2\n",
		"missing lines":  "Name:\tx\n",
		"empty":          "",
		"nnp but absent": "Seccomp:\t2\n",
	} {
		if statusConfined(s) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestVerifyTasks(t *testing.T) {
	mk := func(statuses map[string]string, ended ...string) string {
		dir := t.TempDir()
		for tid, s := range statuses {
			if err := os.Mkdir(filepath.Join(dir, tid), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, tid, "status"), []byte(s), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		for _, tid := range ended {
			if err := os.Mkdir(filepath.Join(dir, tid), 0o700); err != nil { // listed, but no status file
				t.Fatal(err)
			}
		}
		return dir
	}
	good := "NoNewPrivs:\t1\nSeccomp:\t2\n"
	bad := "NoNewPrivs:\t1\nSeccomp:\t0\n"
	if err := verifyTasks(mk(map[string]string{"10": good, "11": good})); err != nil {
		t.Errorf("all confined: %v", err)
	}
	if err := verifyTasks(mk(map[string]string{"10": good}, "11")); err != nil {
		t.Errorf("an ended thread must be skipped: %v", err)
	}
	if err := verifyTasks(mk(map[string]string{"10": good, "11": bad})); err == nil {
		t.Error("a thread without the filter was accepted")
	}
	if err := verifyTasks(mk(nil)); err == nil {
		t.Error("no readable thread was accepted")
	}
	if err := verifyTasks(filepath.Join(t.TempDir(), "gone")); err == nil {
		t.Error("an unreadable directory was accepted")
	}
}
