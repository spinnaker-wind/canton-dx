// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && amd64

package confine

// The linux/amd64 seccomp-BPF preamble, arch_prctl condition, and allowlist
// table for "cdx mcp" (design note docs/internal/design/m4-mcp-readonly.md
// section 14).
//
// # How the filter decides (in order, per system call)
//
//  1. The architecture word must be AUDIT_ARCH_X86_64, otherwise the process
//     is killed. That refuses the 32-bit "int 0x80" ABI, whose system-call
//     numbers mean different calls.
//  2. A system-call number with bit 30 set (0x40000000) kills the process.
//     That refuses the x32 ABI, which reports the x86-64 architecture but
//     numbers its calls differently.
//  3. clone3 returns the error ENOSYS (the only call that does not kill). Its
//     flags are inside a struct in memory that BPF cannot read, so it cannot
//     be checked and is refused outright; ENOSYS makes a caller that probes
//     for it fall back to plain clone, which IS checked.
//  4. Every entry of [entries], in number order: if the number matches and
//     the entry has no condition the call is allowed; if it has a condition
//     the condition decides (allow or kill).
//  5. Anything else kills the process (SECCOMP_RET_KILL_PROCESS). A kill, not
//     an error, so that no handler can swallow the failure and turn it into a
//     tool result, and so that a bug becomes a loud server death.
//
// The filter looks only at registers (the number and the six argument
// words), never at memory a thread could change while the filter runs, so
// there is no check-then-use race.

import "golang.org/x/sys/unix"

// archSetFS is ARCH_SET_FS of arch_prctl (the golang.org/x/sys constant is not
// defined for amd64).
const archSetFS = 0x1002

// x32Bit is the bit that marks an x32-ABI system-call number.
const x32Bit = 0x40000000

// archPreamble emits the x86-64 architecture check, the x32-ABI rejection,
// and loads the system-call number into the accumulator A.
func archPreamble(a *asm) {
	a.add(opLd, 0, 0, offArch, "A = architecture")
	a.add(opJeq, 1, 0, unix.AUDIT_ARCH_X86_64, "x86-64: continue; any other ABI (i386): kill")
	a.add(opRet, 0, 0, retKill, "kill")
	a.add(opLd, 0, 0, offNr, "A = system-call number")
	a.add(opJge, 0, 1, x32Bit, "number >= 0x40000000 (x32 ABI): kill")
	a.add(opRet, 0, 0, retKill, "kill")
}

// archCondBlock returns the condition block for amd64-only entry kinds.
func archCondBlock(k kind) []bi {
	if k == kArchPrctl {
		return []bi{
			{opLd, argLo(0), 0, 0, "A = code (argument 0)"},
			{opJeq, archSetFS, toAllow, toKill, "code is ARCH_SET_FS: allow"},
		}
	}
	return nil
}

// entries is the linux/amd64 allowlist. Order here is by number; the
// generator sorts anyway.
var entries = []entry{
	{unix.SYS_READ, "read", "observed", kNone},
	{unix.SYS_WRITE, "write", "observed: fds 1, 2 and the runtime's own eventfd (the fd number is not fixed), so it cannot be restricted by fd; no writable descriptor can be created (openat is write-filtered), so write reaches only descriptors that existed at start", kNone},
	{unix.SYS_CLOSE, "close", "observed", kNone},
	{unix.SYS_FSTAT, "fstat", "observed", kNone},
	{unix.SYS_MMAP, "mmap", "observed: heap and stack reservations; a shared writable file mapping needs a writable descriptor, which cannot exist", kNone},
	{unix.SYS_MPROTECT, "mprotect", "margin: the runtime changes mapping protections (guard pages, heap growth)", kNone},
	{unix.SYS_MUNMAP, "munmap", "margin: the runtime unmaps stacks and heap arenas", kNone},
	{unix.SYS_RT_SIGACTION, "rt_sigaction", "observed", kNone},
	{unix.SYS_RT_SIGPROCMASK, "rt_sigprocmask", "observed", kNone},
	{unix.SYS_RT_SIGRETURN, "rt_sigreturn", "observed: returns from the preemption signal handler", kNone},
	{unix.SYS_PREAD64, "pread64", "observed", kNone},
	{unix.SYS_SCHED_YIELD, "sched_yield", "observed", kNone},
	{unix.SYS_MADVISE, "madvise", "observed: the scavenger returns memory; the privileged advices need CAP_SYS_ADMIN, which a process under no_new_privs cannot gain", kNone},
	{unix.SYS_NANOSLEEP, "nanosleep", "observed", kNone},
	{unix.SYS_GETPID, "getpid", "observed", kNone},
	{unix.SYS_CLONE, "clone", "observed: thread creation, flags checked", kClone},
	{unix.SYS_EXIT, "exit", "margin: a thread ends (a goroutine that locked its thread returned)", kNone},
	{unix.SYS_FCNTL, "fcntl", "observed: F_GETFD, F_GETFL, F_SETFL; margin: F_SETFD, F_DUPFD_CLOEXEC", kFcntl},
	{unix.SYS_SIGALTSTACK, "sigaltstack", "observed: every new thread sets its signal stack", kNone},
	{unix.SYS_GETDENTS64, "getdents64", "margin: needed only by the all-threads read-back of /proc/self/task after the install", kNone},
	{unix.SYS_PRCTL, "prctl", "observed: PR_SET_VMA anon name only", kPrctl},
	{unix.SYS_ARCH_PRCTL, "arch_prctl", "observed: ARCH_SET_FS only", kArchPrctl},
	{unix.SYS_GETTID, "gettid", "observed", kNone},
	{unix.SYS_FUTEX, "futex", "observed", kNone},
	{unix.SYS_RESTART_SYSCALL, "restart_syscall", "margin: the kernel re-enters a sleep interrupted by a signal through this number", kNone},
	{unix.SYS_CLOCK_GETTIME, "clock_gettime", "margin: the runtime's clock when the vDSO is unavailable", kNone},
	{unix.SYS_CLOCK_NANOSLEEP, "clock_nanosleep", "margin: timers", kNone},
	{unix.SYS_EXIT_GROUP, "exit_group", "observed", kNone},
	{unix.SYS_EPOLL_CTL, "epoll_ctl", "observed", kNone},
	{unix.SYS_TGKILL, "tgkill", "observed: the runtime preempts a thread with SIGURG; only this process's own pid", kTgkill},
	{unix.SYS_OPENAT, "openat", "observed: os.Root opens; read-only flags only", kOpenat},
	{unix.SYS_NEWFSTATAT, "newfstatat", "observed", kNone},
	{unix.SYS_SET_ROBUST_LIST, "set_robust_list", "observed on cgo builds: glibc pthread start_thread registers the new thread's per-thread robust futex list", kNone},
	{unix.SYS_EPOLL_PWAIT, "epoll_pwait", "observed", kNone},
	{unix.SYS_EVENTFD2, "eventfd2", "margin: the runtime creates its poller wake-up descriptor lazily on first use", kNone},
	{unix.SYS_EPOLL_CREATE1, "epoll_create1", "margin: the runtime creates its poller lazily on first use", kNone},
	{unix.SYS_SCHED_GETAFFINITY, "sched_getaffinity", "observed in the spike, and seen AFTER the install under CPU load: the kernel log named syscall 204 when a confined helper died and the thread showed Seccomp: 3 (dying). It only reads the CPU affinity mask of the calling thread", kNone},
	{unix.SYS_GETRANDOM, "getrandom", "margin: crypto/rand, used by libraries for identifiers", kNone},
	{unix.SYS_RSEQ, "rseq", "observed on cgo builds: glibc pthread start_thread registers restartable sequences for the new thread (fatal in glibc if main thread succeeded at startup and child gets ENOSYS)", kNone},
}
