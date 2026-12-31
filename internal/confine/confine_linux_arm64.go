// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && arm64

package confine

// The linux/arm64 seccomp-BPF preamble and allowlist table for "cdx mcp".
//
// # How the filter decides (in order, per system call)
//
//  1. The architecture word must be AUDIT_ARCH_AARCH64 (0xc00000b7), otherwise
//     the process is killed. That refuses the 32-bit ARM compat ABI
//     (AUDIT_ARCH_ARM, 0x40000028) and any other ABI whose system-call numbers
//     mean different calls.
//  2. Linux AArch64 has no x32-equivalent high-bit ABI flag, so no bit-30
//     check is needed after AUDIT_ARCH_AARCH64 has been verified.
//  3. clone3 (435) returns the error ENOSYS (the only call that does not
//     kill). Its flags live in a user-space struct that classic BPF cannot
//     read; ENOSYS makes glibc pthread_create fall back to plain clone (220),
//     whose flags register IS checked.
//  4. Every entry of [entries], in number order: if the number matches and
//     the entry has no condition the call is allowed; if it has a condition
//     the condition decides (allow or kill).
//  5. Anything else kills the process (SECCOMP_RET_KILL_PROCESS).
//
// # Mapping from linux/amd64
//
// Every linux/amd64 entry maps 1:1 to its linux/arm64 generic-table
// (asm-generic/unistd.h) equivalent with identical argument conditions,
// except arch_prctl, which does not exist on linux/arm64 (AArch64 sets
// thread-local storage via TPIDR_EL0 and CLONE_SETTLS). Because the
// linux/amd64 table already used only the modern *at and epoll2 calls
// (openat, newfstatat, epoll_create1, epoll_pwait, eventfd2, clone), no
// legacy-to-*at widening occurs.

import "golang.org/x/sys/unix"

// archPreamble emits the AArch64 architecture check (failing closed on 32-bit
// ARM compat or any other ABI) and loads the system-call number into A.
func archPreamble(a *asm) {
	a.add(opLd, 0, 0, offArch, "A = architecture")
	a.add(opJeq, 1, 0, unix.AUDIT_ARCH_AARCH64, "aarch64: continue; any other ABI (32-bit arm): kill")
	a.add(opRet, 0, 0, retKill, "kill")
	a.add(opLd, 0, 0, offNr, "A = system-call number")
}

// archCondBlock returns nil on linux/arm64 because arch_prctl does not exist
// on AArch64; all five conditional syscalls (openat, clone, tgkill, prctl,
// fcntl) are handled by the shared condBlock.
func archCondBlock(_ kind) []bi { return nil }

// entries is the linux/arm64 allowlist (38 syscalls; amd64's 39 minus
// arch_prctl). Order here is by arm64 system-call number; the generator sorts
// anyway. Every row documents why the call is permitted and how it maps to
// the amd64 table.
var entries = []entry{
	// 19: Go netpoller lazy wake-up descriptor (same role as amd64 nr 290).
	{unix.SYS_EVENTFD2, "eventfd2", "margin: the runtime creates its poller wake-up descriptor lazily on first use", kNone},
	// 20: Go netpoller lazy epoll descriptor (same role as amd64 nr 291).
	{unix.SYS_EPOLL_CREATE1, "epoll_create1", "margin: the runtime creates its poller lazily on first use", kNone},
	// 21: Go netpoller registration (same role as amd64 nr 233).
	{unix.SYS_EPOLL_CTL, "epoll_ctl", "observed: Go netpoller registration", kNone},
	// 22: Go netpoller wait (same role as amd64 nr 281).
	{unix.SYS_EPOLL_PWAIT, "epoll_pwait", "observed: Go netpoller wait", kNone},
	// 25: Descriptor flags only; restricted by kFcntl to F_GETFD, F_SETFD, F_GETFL, F_SETFL, F_DUPFD_CLOEXEC (same role as amd64 nr 72).
	{unix.SYS_FCNTL, "fcntl", "observed: F_GETFD, F_GETFL, F_SETFL; margin: F_SETFD, F_DUPFD_CLOEXEC", kFcntl},
	// 56: Workspace and /proc/self opens; restricted by kOpenat to read-only flags only (same role as amd64 nr 257).
	{unix.SYS_OPENAT, "openat", "observed: os.Root opens; read-only flags only", kOpenat},
	// 57: Close file descriptors (same role as amd64 nr 3).
	{unix.SYS_CLOSE, "close", "observed", kNone},
	// 61: Directory listings for /proc/self/task read-back and workspace reads (same role as amd64 nr 217).
	{unix.SYS_GETDENTS64, "getdents64", "margin: needed by the all-threads read-back of /proc/self/task after the install and workspace directory listings", kNone},
	// 63: Read stdin, workspace files, and /proc/self (same role as amd64 nr 0).
	{unix.SYS_READ, "read", "observed", kNone},
	// 64: Write stdout, stderr, and the runtime's eventfd; openat is write-filtered so no writable file descriptor can be opened (same role as amd64 nr 1).
	{unix.SYS_WRITE, "write", "observed: fds 1, 2 and the runtime's own eventfd; no writable descriptor can be created (openat is write-filtered), so write reaches only descriptors that existed at start", kNone},
	// 67: Positional reads from workspace files (same role as amd64 nr 17).
	{unix.SYS_PREAD64, "pread64", "observed", kNone},
	// 79: Path-relative stat for os.Stat and os.Root (same role as amd64 nr 262).
	{unix.SYS_NEWFSTATAT, "newfstatat", "observed", kNone},
	// 80: Stat already-opened descriptors (same role as amd64 nr 5).
	{unix.SYS_FSTAT, "fstat", "observed", kNone},
	// 93: Single OS thread exit (same role as amd64 nr 60).
	{unix.SYS_EXIT, "exit", "margin: a thread ends (a goroutine that locked its thread returned)", kNone},
	// 94: Process exit (same role as amd64 nr 231).
	{unix.SYS_EXIT_GROUP, "exit_group", "observed", kNone},
	// 98: Go runtime locks and thread parking (same role as amd64 nr 202).
	{unix.SYS_FUTEX, "futex", "observed", kNone},
	// 99: glibc pthread start_thread robust futex list registration on cgo builds (same role as amd64 nr 273).
	{unix.SYS_SET_ROBUST_LIST, "set_robust_list", "observed on cgo builds: glibc pthread start_thread registers the new thread's per-thread robust futex list", kNone},
	// 101: Go runtime short sleeps (same role as amd64 nr 35).
	{unix.SYS_NANOSLEEP, "nanosleep", "observed", kNone},
	// 113: Go runtime clock fallback when vDSO is unavailable (same role as amd64 nr 228).
	{unix.SYS_CLOCK_GETTIME, "clock_gettime", "margin: the runtime's clock when the vDSO is unavailable", kNone},
	// 115: Go runtime timers (same role as amd64 nr 230).
	{unix.SYS_CLOCK_NANOSLEEP, "clock_nanosleep", "margin: timers", kNone},
	// 123: Read-only CPU affinity query for the calling thread (same role as amd64 nr 204).
	{unix.SYS_SCHED_GETAFFINITY, "sched_getaffinity", "observed: reads the CPU affinity mask of the calling thread", kNone},
	// 124: Go scheduler thread yield (same role as amd64 nr 24).
	{unix.SYS_SCHED_YIELD, "sched_yield", "observed", kNone},
	// 128: Kernel restart of signal-interrupted sleeps (same role as amd64 nr 219).
	{unix.SYS_RESTART_SYSCALL, "restart_syscall", "margin: the kernel re-enters a sleep interrupted by a signal through this number", kNone},
	// 131: Go runtime SIGURG thread preemption; restricted by kTgkill to this process's own PID (same role as amd64 nr 234).
	{unix.SYS_TGKILL, "tgkill", "observed: the runtime preempts a thread with SIGURG; only this process's own pid", kTgkill},
	// 132: Per-thread alternate signal stack setup (same role as amd64 nr 131).
	{unix.SYS_SIGALTSTACK, "sigaltstack", "observed: every new thread sets its signal stack", kNone},
	// 134: Go runtime signal handler registration (same role as amd64 nr 13).
	{unix.SYS_RT_SIGACTION, "rt_sigaction", "observed", kNone},
	// 135: Go runtime thread signal mask updates (same role as amd64 nr 14).
	{unix.SYS_RT_SIGPROCMASK, "rt_sigprocmask", "observed", kNone},
	// 139: Return from preemption signal handler (same role as amd64 nr 15).
	{unix.SYS_RT_SIGRETURN, "rt_sigreturn", "observed: returns from the preemption signal handler", kNone},
	// 167: Anonymous VMA naming only; restricted by kPrctl to PR_SET_VMA + PR_SET_VMA_ANON_NAME (same role as amd64 nr 157).
	{unix.SYS_PRCTL, "prctl", "observed: PR_SET_VMA anon name only", kPrctl},
	// 172: Process ID lookup (same role as amd64 nr 39).
	{unix.SYS_GETPID, "getpid", "observed", kNone},
	// 178: Thread ID lookup (same role as amd64 nr 186).
	{unix.SYS_GETTID, "gettid", "observed", kNone},
	// 215: Go runtime unmaps stacks and heap arenas (same role as amd64 nr 11).
	{unix.SYS_MUNMAP, "munmap", "margin: the runtime unmaps stacks and heap arenas", kNone},
	// 220: Thread creation only; restricted by kClone to the Go/glibc thread flag mask (same role as amd64 nr 56).
	{unix.SYS_CLONE, "clone", "observed: thread creation, flags checked", kClone},
	// 222: Heap and stack reservations; shared writable file mapping requires a writable fd, which cannot exist (same role as amd64 nr 9).
	{unix.SYS_MMAP, "mmap", "observed: heap and stack reservations; a shared writable file mapping needs a writable descriptor, which cannot exist", kNone},
	// 226: Guard pages and heap growth (same role as amd64 nr 10).
	{unix.SYS_MPROTECT, "mprotect", "margin: the runtime changes mapping protections (guard pages, heap growth)", kNone},
	// 233: Go memory scavenger; privileged advices require CAP_SYS_ADMIN, unreachable under no_new_privs (same role as amd64 nr 28).
	{unix.SYS_MADVISE, "madvise", "observed: the scavenger returns memory; the privileged advices need CAP_SYS_ADMIN, which a process under no_new_privs cannot gain", kNone},
	// 278: crypto/rand entropy (same role as amd64 nr 318).
	{unix.SYS_GETRANDOM, "getrandom", "margin: crypto/rand, used by libraries for identifiers", kNone},
	// 293: glibc pthread start_thread restartable sequence registration on cgo builds (same role as amd64 nr 334).
	{unix.SYS_RSEQ, "rseq", "observed on cgo builds: glibc pthread start_thread registers restartable sequences for the new thread (fatal in glibc if main thread succeeded at startup and child gets ENOSYS)", kNone},
}
