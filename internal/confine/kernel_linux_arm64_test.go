// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && arm64

package confine

import "strconv"

// deniedProcess are the process, network and escape-hatch calls that must die
// by SIGSYS on linux/arm64. Literal asm-generic/unistd.h numbers, never shared
// with the production allowlist constants.
var deniedProcess = []attempt{
	raw("execve /bin/true", 221),
	raw("execveat", 281),
	raw("clone without CLONE_THREAD (SIGCHLD)", 220, 17),
	raw("clone with CLONE_THREAD and CLONE_NEWUSER", 220, 0xd0f00|0x10000000),
	raw("clone with a new mount namespace", 220, 0xd0f00|0x20000),
	raw("socket AF_INET", 198, 2, 1, 0),
	raw("socket AF_INET6", 198, 10, 1, 0),
	raw("socket AF_UNIX", 198, 1, 1, 0),
	raw("socket AF_NETLINK", 198, 16, 3, 0),
	raw("socketpair AF_UNIX", 199, 1, 1, 0),
	raw("connect", 203),
	raw("bind", 200),
	raw("listen", 201),
	raw("accept", 202),
	raw("accept4", 242),
	raw("io_uring_setup", 425, 1),
	raw("ptrace PTRACE_TRACEME", 117, 0),
	raw("unshare(0)", 97, 0),
	raw("mount", 40),
	raw("chroot", 51),
	raw("setns", 268),
	raw("bpf", 280),
	raw("userfaultfd", 282),
	raw("perf_event_open", 241),
	raw("memfd_create", 279),
	raw("keyctl", 219),
	raw("process_vm_readv", 270),
	raw("open_by_handle_at", 265),
	raw("personality", 92, 0xffffffff),
	raw("kill own pid", 129),
	raw("tkill", 130),
	raw("rt_sigqueueinfo", 138),
	raw("seccomp after install", 277, 1, 0),
	raw("prctl PR_SET_NO_NEW_PRIVS after install", 167, 38, 1),
	raw("prctl PR_SET_SECCOMP", 167, 22, 2),
	raw("fcntl F_DUPFD", 25, 1, 0),
	raw("fcntl F_SETLK", 25, 1, 6),
	raw("openat2", 437),
	{"tgkill of the parent process", []string{"tgkill", "parent", "0"}},
}

var plainTwinAttempts = []attempt{
	raw("socket AF_INET", 198, 2, 1, 0),
	raw("socketpair AF_UNIX", 199, 1, 1, 0),
	raw("unshare(0)", 97, 0),
	{"tgkill of the parent process", []string{"tgkill", "parent", "0"}},
	raw("clone3", 435),
}

// writeClassAllowedFlags: O_RDONLY (0), O_CLOEXEC (0x80000), and
// O_CLOEXEC|O_NOFOLLOW|O_NONBLOCK (0x88800; on arm64 O_NOFOLLOW is 0x8000).
var writeClassAllowedFlags = []string{"0", "0x80000", "0x88800"}

func writeClassDeniedRows(dir, file, newp string) []attempt {
	return []attempt{
		{"openat O_WRONLY", []string{"openat", "1", newp}},
		{"openat O_RDWR", []string{"openat", "2", file}},
		{"openat O_RDONLY|O_CREAT", []string{"openat", "0x40", newp}},
		{"openat O_WRONLY|O_CREAT|O_TRUNC", []string{"openat", strconv.Itoa(1 | 0x40 | 0x200), file}},
		{"openat O_WRONLY|O_APPEND", []string{"openat", strconv.Itoa(1 | 0x400), file}},
		// On arm64 O_TMPFILE is 0x404000 (O_DIRECTORY=0x4000 | __O_TMPFILE=0x400000).
		{"openat O_RDWR|O_TMPFILE", []string{"openat", strconv.Itoa(2 | 0x404000), dir}},
		{"openat O_WRONLY|O_CLOEXEC", []string{"openat", strconv.Itoa(1 | 0x80000), file}},
		raw("unlinkat", 35),
		raw("renameat", 38),
		raw("renameat2", 276),
		raw("mkdirat", 34),
		raw("linkat", 37),
		raw("symlinkat", 36),
		raw("fchmod", 52),
		raw("fchmodat", 53),
		raw("fchown", 55),
		raw("fchownat", 54),
		raw("truncate", 45),
		raw("ftruncate", 46),
		raw("fallocate", 47),
		raw("utimensat", 88),
		raw("mknodat", 33),
		raw("setxattr", 5),
		raw("lsetxattr", 6),
		raw("fsetxattr", 7),
		raw("removexattr", 14),
		raw("lremovexattr", 15),
		raw("fremovexattr", 16),
		raw("pwrite64", 68),
		raw("writev", 66),
		raw("sendfile", 71),
		raw("copy_file_range", 285),
	}
}
