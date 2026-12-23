// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && amd64

package confine

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The kernel-run rows of the write-class filter (design note section 14.6,
// commit 3 of S10). Each row runs in its own confined helper child, in a
// fresh temporary directory, so that even a filter that wrongly allowed the
// call could only touch that directory.

// wcTarget is a file that exists before the attempt.
func wcDir(t *testing.T) (dir, file string) {
	t.Helper()
	dir = t.TempDir()
	file = filepath.Join(dir, "target.txt")
	if err := os.WriteFile(file, []byte("keep me\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, file
}

func TestKernelWriteClassDenied(t *testing.T) {
	dir, file := wcDir(t)
	newp := filepath.Join(dir, "new.txt")
	link := filepath.Join(dir, "link.txt")
	rows := []attempt{
		{"openat O_WRONLY", []string{"openat", "1", newp}},
		{"openat O_RDWR", []string{"openat", "2", file}},
		{"openat O_RDONLY|O_CREAT", []string{"openat", "0x40", newp}},
		{"openat O_WRONLY|O_CREAT|O_TRUNC", []string{"openat", strconv.Itoa(1 | 0x40 | 0x200), file}},
		{"openat O_WRONLY|O_APPEND", []string{"openat", strconv.Itoa(1 | 0x400), file}},
		{"openat O_RDWR|O_TMPFILE", []string{"openat", strconv.Itoa(2 | 0x410000), dir}},
		{"openat O_WRONLY|O_CLOEXEC", []string{"openat", strconv.Itoa(1 | 0x80000), file}},
		raw("creat", 85),
		raw("open (legacy)", 2),
		raw("unlink", 87),
		raw("unlinkat", 263),
		raw("rename", 82),
		raw("renameat", 264),
		raw("renameat2", 316),
		raw("mkdir", 83),
		raw("mkdirat", 258),
		raw("rmdir", 84),
		raw("link", 86),
		raw("linkat", 265),
		raw("symlink", 88),
		raw("symlinkat", 266),
		raw("chmod", 90),
		raw("fchmod", 91),
		raw("fchmodat", 268),
		raw("chown", 92),
		raw("fchown", 93),
		raw("lchown", 94),
		raw("fchownat", 260),
		raw("truncate", 76),
		raw("ftruncate", 77),
		raw("fallocate", 284),
		raw("utime", 132),
		raw("utimes", 235),
		raw("utimensat", 280),
		raw("futimesat", 261),
		raw("mknod", 133),
		raw("mknodat", 259),
		raw("setxattr", 188),
		raw("lsetxattr", 189),
		raw("fsetxattr", 190),
		raw("removexattr", 197),
		raw("lremovexattr", 198),
		raw("fremovexattr", 199),
		raw("pwrite64", 18),
		raw("writev", 20),
		raw("sendfile", 40),
		raw("copy_file_range", 326),
	}
	_ = link
	for _, a := range rows {
		o := runHelper(t, nil, append([]string{"confined"}, a.args...)...)
		if !o.killedBySIGSYS() {
			t.Errorf("%s: %s; want death by SIGSYS", a.name, o)
		}
	}
	// Nothing was created or changed in the directory.
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 1 || ents[0].Name() != "target.txt" {
		t.Errorf("directory changed: %v", ents)
	}
	if b, _ := os.ReadFile(file); string(b) != "keep me\n" {
		t.Errorf("target changed: %q", b)
	}
}

// TestKernelWriteClassAllowed: read-only opens still work under the filter,
// and the plain twin shows that a write-class open succeeds without it.
func TestKernelWriteClassAllowed(t *testing.T) {
	_, file := wcDir(t)
	for _, flags := range []string{"0", "0x80000", "0xa0800"} {
		o := runHelper(t, nil, "confined", "openat", flags, file)
		if o.signaled || o.code != 0 || !strings.Contains(o.stdout, "SURVIVED") || strings.Contains(o.stdout, "errno=") && !strings.Contains(o.stdout, "errno=0") {
			t.Errorf("confined openat %s read-only: %s; want success", flags, o)
		}
	}
	o := runHelper(t, nil, "plain", "openat", "1", file)
	if o.signaled || !strings.Contains(o.stdout, "SURVIVED") {
		t.Errorf("plain openat O_WRONLY: %s; want SURVIVED", o)
	}
}
