// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && amd64

package confine

import "strconv"

// deniedProcess are the process, network and escape-hatch calls that must die
// by SIGSYS (design note 14.4). Literal linux/amd64 numbers.
var deniedProcess = []attempt{
	raw("execve /bin/true", 59),
	raw("execveat", 322),
	raw("fork", 57),
	raw("vfork", 58),
	raw("clone without CLONE_THREAD (SIGCHLD)", 56, 17),
	raw("clone with CLONE_THREAD and CLONE_NEWUSER", 56, 0xd0f00|0x10000000),
	raw("clone with a new mount namespace", 56, 0xd0f00|0x20000),
	raw("socket AF_INET", 41, 2, 1, 0),
	raw("socket AF_INET6", 41, 10, 1, 0),
	raw("socket AF_UNIX", 41, 1, 1, 0),
	raw("socket AF_NETLINK", 41, 16, 3, 0),
	raw("socketpair AF_UNIX", 53, 1, 1, 0),
	raw("connect", 42),
	raw("bind", 49),
	raw("listen", 50),
	raw("accept", 43),
	raw("accept4", 288),
	raw("io_uring_setup", 425, 1),
	raw("ptrace PTRACE_TRACEME", 101, 0),
	raw("unshare(0)", 272, 0),
	raw("mount", 165),
	raw("chroot", 161),
	raw("setns", 308),
	raw("bpf", 321),
	raw("userfaultfd", 323),
	raw("perf_event_open", 298),
	raw("memfd_create", 319),
	raw("keyctl", 250),
	raw("process_vm_readv", 310),
	raw("open_by_handle_at", 304),
	raw("personality", 135, 0xffffffff),
	raw("kill own pid", 62),
	raw("tkill", 200),
	raw("rt_sigqueueinfo", 129),
	raw("seccomp after install", 317, 1, 0),
	raw("prctl PR_SET_NO_NEW_PRIVS after install", 157, 38, 1),
	raw("prctl PR_SET_SECCOMP", 157, 22, 2),
	raw("fcntl F_DUPFD", 72, 1, 0),
	raw("fcntl F_SETLK", 72, 1, 6),
	raw("arch_prctl ARCH_SET_GS", 158, 0x1001),
	raw("openat2", 437),
	raw("x32 getpid", 39|0x40000000),
	raw("x32 read", 0x40000000),
	{"tgkill of the parent process", []string{"tgkill", "parent", "0"}},
}

var plainTwinAttempts = []attempt{
	raw("socket AF_INET", 41, 2, 1, 0),
	raw("socketpair AF_UNIX", 53, 1, 1, 0),
	raw("unshare(0)", 272, 0),
	raw("x32 getpid", 39|0x40000000),
	{"tgkill of the parent process", []string{"tgkill", "parent", "0"}},
	raw("clone3", 435),
}

// writeClassAllowedFlags: O_RDONLY, O_CLOEXEC, O_CLOEXEC|O_NOFOLLOW|O_NONBLOCK on amd64.
var writeClassAllowedFlags = []string{"0", "0x80000", "0xa0800"}

func writeClassDeniedRows(dir, file, newp string) []attempt {
	return []attempt{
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
}
