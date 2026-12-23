// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && amd64

package confine

// The seccomp filter of "cdx mcp" for linux/amd64: the allowlist tables, the
// generator that turns them into classic BPF, the install sequence and
// [Apply] (design note docs/design/m4-mcp-readonly.md section 14). This is
// the only file of the repository that imports golang.org/x/sys/unix (guard
// G1; the module is already in go.sum, so no dependency is added).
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
//
// # Where the allowlist comes from
//
// It was DERIVED BY OBSERVATION, not written from memory (design note 14.7):
// a throw-away ptrace recorder (never committed) ran the real "cdx mcp" child
// through a sweep of every tool with hostile and oversized inputs and recorded
// every system call number and the arguments that matter; the evidence is in
// the S10 request. The entries marked "observed" were seen; the entries marked
// "margin" were not seen but are used by the Go runtime in paths a sweep may
// not reach, each with a written reason. The proofs in the tests (a
// kernel-run table of denied calls, positive controls that exercise rare
// runtime paths, and a long soak) are what keeps the margin honest. The header
// of the committed BPF golden names the Go version, so a toolchain bump fails
// the golden test and forces a review of this table.

import (
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// kind selects the argument condition of an entry.
type kind int

const (
	// kNone: allowed whatever the arguments.
	kNone kind = iota
	// kOpenat: openat with the flags word (argument 2) free of every
	// write-class bit: access mode other than read-only, O_CREAT, O_TRUNC,
	// O_APPEND and the __O_TMPFILE bit. This is the write-class filter of
	// design note 14.6.
	kOpenat
	// kClone: clone with exactly the thread-creating flag set of the Go
	// runtime (see cloneRequired and cloneAllowed).
	kClone
	// kTgkill: tgkill whose thread-group id (argument 0) is this process.
	kTgkill
	// kPrctl: prctl for PR_SET_VMA with PR_SET_VMA_ANON_NAME only (the Go
	// runtime names its memory mappings).
	kPrctl
	// kArchPrctl: arch_prctl with ARCH_SET_FS only (the runtime sets the
	// thread-local-storage base of a new thread).
	kArchPrctl
	// kFcntl: fcntl with one of five harmless commands.
	kFcntl
)

// entry is one allowed system call.
type entry struct {
	// nr is the amd64 system-call number.
	nr uint32
	// name is the call's name, for the listing.
	name string
	// why is "observed" or "margin: <reason>".
	why string
	// k is the argument condition.
	k kind
}

// entries is the allowlist. It is the table the S10 review reads row by row
// (the "review row" column of the design note). Order here is by number; the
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

// The thread-creation flags on linux/amd64:
//   - Pure-Go runtime.clone (CGO_ENABLED=0): 0xd0f00
//     (CLONE_VM|CLONE_FS|CLONE_FILES|CLONE_SIGHAND|CLONE_THREAD|CLONE_SYSVSEM|CLONE_SETTLS).
//   - glibc pthread_create fallback from clone3 ENOSYS (default CGO_ENABLED=1
//     builds where runtime/cgo is linked via net): 0x3d0f00, which adds
//     CLONE_PARENT_SETTID (0x100000, stores the new thread's TID in the shared
//     address space) and CLONE_CHILD_CLEARTID (0x200000, clears that TID and
//     wakes a futex on thread exit).
//
// The rule is the "mask" form: every bit of cloneRequired must be set, and no
// bit outside cloneAllowed may be set. CLONE_VM, CLONE_FS, CLONE_FILES,
// CLONE_SIGHAND and CLONE_THREAD are all required, so a process-creating clone
// (fork-like, CLONE_VFORK, any namespace flag, CLONE_PTRACE, CLONE_PARENT,
// CLONE_PIDFD, or any exit-signal byte) is still killed.
const (
	cloneRequired = unix.CLONE_VM | unix.CLONE_FS | unix.CLONE_FILES | unix.CLONE_SIGHAND | unix.CLONE_THREAD
	cloneAllowed  = cloneRequired | unix.CLONE_SYSVSEM | unix.CLONE_SETTLS | unix.CLONE_PARENT_SETTID | unix.CLONE_CHILD_CLEARTID
)

// openatWriteMask are the bits of the openat flags word that make an open a
// write-class operation: any access mode but read-only (the two low bits),
// O_CREAT, O_TRUNC, O_APPEND and the __O_TMPFILE bit (O_TMPFILE without its
// O_DIRECTORY half, so either half of an O_TMPFILE request is caught).
const openatWriteMask = 3 | unix.O_CREAT | unix.O_TRUNC | unix.O_APPEND | (unix.O_TMPFILE &^ unix.O_DIRECTORY)

// archSetFS is ARCH_SET_FS of arch_prctl (the golang.org/x/sys constant is not
// defined for amd64).
const archSetFS = 0x1002

// x32Bit is the bit that marks an x32-ABI system-call number.
const x32Bit = 0x40000000

// fcntlCmds are the fcntl commands allowed (0 is not among them).
var fcntlCmds = []uint32{unix.F_GETFD, unix.F_SETFD, unix.F_GETFL, unix.F_SETFL, unix.F_DUPFD_CLOEXEC}

// Offsets into struct seccomp_data of the kernel (little endian).
const (
	offNr   = 0
	offArch = 4
	offArgs = 16
)

// BPF opcodes used. Only these appear in a program of this package; the test
// interpreter implements exactly this set.
const (
	opLd   = unix.BPF_LD | unix.BPF_W | unix.BPF_ABS
	opJeq  = unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K
	opJge  = unix.BPF_JMP | unix.BPF_JGE | unix.BPF_K
	opJset = unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K
	opAnd  = unix.BPF_ALU | unix.BPF_AND | unix.BPF_K
	opRet  = unix.BPF_RET | unix.BPF_K
)

// Return values.
const (
	retAllow = unix.SECCOMP_RET_ALLOW
	retKill  = unix.SECCOMP_RET_KILL_PROCESS
	retNosys = unix.SECCOMP_RET_ERRNO | uint32(unix.ENOSYS)
)

// target says where a jump inside a condition block goes.
type target int

const (
	toNext target = iota // the next instruction of the block
	toAllow
	toKill
)

// bi is one instruction of a condition block (jump targets symbolic).
type bi struct {
	code uint16
	k    uint32
	t, f target // used by jump instructions only
	note string
}

// asm collects the program and a note for each instruction.
type asm struct {
	ins   []unix.SockFilter
	notes []string
}

func (a *asm) add(code uint16, jt, jf uint8, k uint32, note string) {
	a.ins = append(a.ins, unix.SockFilter{Code: code, Jt: jt, Jf: jf, K: k})
	a.notes = append(a.notes, note)
}

// block appends a condition block followed by its two terminal returns (allow
// then kill) and resolves the symbolic targets into relative offsets. The
// first instruction of the entry (the number test) must already be added by
// the caller with a false-jump over the whole block.
func (a *asm) block(b []bi) {
	n := len(b)
	for i, x := range b {
		jt, jf := uint8(0), uint8(0)
		off := func(t target) uint8 {
			switch t {
			case toAllow:
				return uint8(n - i - 1)
			case toKill:
				return uint8(n + 1 - i - 1)
			}
			return 0
		}
		if x.code == opJeq || x.code == opJge || x.code == opJset {
			jt, jf = off(x.t), off(x.f)
		}
		a.add(x.code, jt, jf, x.k, x.note)
	}
	a.add(opRet, 0, 0, retAllow, "allow")
	a.add(opRet, 0, 0, retKill, "kill")
}

// argLo and argHi are the offsets of the low and high 32-bit halves of
// argument i.
func argLo(i int) uint32 { return uint32(offArgs + 8*i) }
func argHi(i int) uint32 { return argLo(i) + 4 }

// condBlock returns the condition block of an entry kind, for a process id.
func condBlock(k kind, pid uint32) []bi {
	switch k {
	case kOpenat:
		return []bi{
			{opLd, argLo(2), 0, 0, "A = flags (argument 2, low word)"},
			{opJset, openatWriteMask, toKill, toAllow, "any write-class bit (access mode, O_CREAT, O_TRUNC, O_APPEND, __O_TMPFILE) set: kill"},
		}
	case kClone:
		return []bi{
			{opLd, argHi(0), 0, 0, "A = flags, high word"},
			{opJeq, 0, toNext, toKill, "high word must be zero"},
			{opLd, argLo(0), 0, 0, "A = flags, low word"},
			{opJset, ^uint32(cloneAllowed), toKill, toNext, "any bit outside the allowed thread flags: kill"},
			{opAnd, cloneRequired, 0, 0, "A = flags & required"},
			{opJeq, cloneRequired, toAllow, toKill, "all required thread flags set: allow"},
		}
	case kTgkill:
		return []bi{
			{opLd, argHi(0), 0, 0, "A = tgid (argument 0), high word"},
			{opJeq, 0, toNext, toKill, "high word must be zero"},
			{opLd, argLo(0), 0, 0, "A = tgid (argument 0), low word"},
			{opJeq, pid, toAllow, toKill, "tgid is this process: allow"},
		}
	case kPrctl:
		return []bi{
			{opLd, argLo(0), 0, 0, "A = option (argument 0)"},
			{opJeq, unix.PR_SET_VMA, toNext, toKill, "option is PR_SET_VMA"},
			{opLd, argLo(1), 0, 0, "A = sub-option (argument 1)"},
			{opJeq, unix.PR_SET_VMA_ANON_NAME, toAllow, toKill, "sub-option is PR_SET_VMA_ANON_NAME: allow"},
		}
	case kArchPrctl:
		return []bi{
			{opLd, argLo(0), 0, 0, "A = code (argument 0)"},
			{opJeq, archSetFS, toAllow, toKill, "code is ARCH_SET_FS: allow"},
		}
	case kFcntl:
		b := []bi{{opLd, argLo(1), 0, 0, "A = command (argument 1)"}}
		for i, c := range fcntlCmds {
			f := toNext
			if i == len(fcntlCmds)-1 {
				f = toKill
			}
			b = append(b, bi{opJeq, c, toAllow, f, fmt.Sprintf("command %#x: allow", c)})
		}
		return b
	}
	return nil
}

// Program returns the complete filter for a process id, with a note for every
// instruction. The process id appears only in the tgkill condition.
func Program(pid uint32) ([]unix.SockFilter, []string) {
	a := &asm{}
	a.add(opLd, 0, 0, offArch, "A = architecture")
	a.add(opJeq, 1, 0, unix.AUDIT_ARCH_X86_64, "x86-64: continue; any other ABI (i386): kill")
	a.add(opRet, 0, 0, retKill, "kill")
	a.add(opLd, 0, 0, offNr, "A = system-call number")
	a.add(opJge, 0, 1, x32Bit, "number >= 0x40000000 (x32 ABI): kill")
	a.add(opRet, 0, 0, retKill, "kill")
	a.add(opJeq, 0, 1, unix.SYS_CLONE3, "clone3 (flags unreadable): ENOSYS")
	a.add(opRet, 0, 0, retNosys, "return ENOSYS")
	es := append([]entry(nil), entries...)
	sort.Slice(es, func(i, j int) bool { return es[i].nr < es[j].nr })
	for _, e := range es {
		cb := condBlock(e.k, pid)
		if cb == nil {
			a.add(opJeq, 0, 1, e.nr, "nr == "+e.name)
			a.add(opRet, 0, 0, retAllow, "allow "+e.name)
			continue
		}
		a.add(opJeq, 0, uint8(len(cb)+2), e.nr, "nr == "+e.name+" (conditional)")
		a.block(cb)
	}
	a.add(opRet, 0, 0, retKill, "default: kill")
	return a.ins, a.notes
}

// Listing returns the human-readable listing of [Program]: one line per
// instruction with its raw bytes, a decoded mnemonic and the note. The golden
// file of the tests holds exactly this text under a header, and the reviewer
// reads it instruction by instruction.
func Listing(pid uint32) string {
	ins, notes := Program(pid)
	var b strings.Builder
	for i, x := range ins {
		fmt.Fprintf(&b, "%04d  %04x %02x %02x %08x  %-34s ; %s\n", i, x.Code, x.Jt, x.Jf, x.K, mnemonic(i, x), notes[i])
	}
	return b.String()
}

// mnemonic decodes one instruction of the opcode set above. Jump targets are
// shown as absolute instruction numbers.
func mnemonic(i int, x unix.SockFilter) string {
	switch x.Code {
	case opLd:
		return "ld   " + seccompField(x.K)
	case opJeq:
		return fmt.Sprintf("jeq  #%#x  t->%04d f->%04d", x.K, i+1+int(x.Jt), i+1+int(x.Jf))
	case opJge:
		return fmt.Sprintf("jge  #%#x  t->%04d f->%04d", x.K, i+1+int(x.Jt), i+1+int(x.Jf))
	case opJset:
		return fmt.Sprintf("jset #%#x  t->%04d f->%04d", x.K, i+1+int(x.Jt), i+1+int(x.Jf))
	case opAnd:
		return fmt.Sprintf("and  #%#x", x.K)
	case opRet:
		switch {
		case x.K == retAllow:
			return "ret  ALLOW"
		case x.K == retKill:
			return "ret  KILL_PROCESS"
		case x.K&0xffff0000 == unix.SECCOMP_RET_ERRNO:
			return fmt.Sprintf("ret  ERRNO(%d)", x.K&0xffff)
		}
	}
	return "?"
}

// seccompField names an offset into struct seccomp_data.
func seccompField(off uint32) string {
	switch {
	case off == offNr:
		return "nr"
	case off == offArch:
		return "arch"
	case off >= offArgs && off < offArgs+48:
		half := "lo"
		if (off-offArgs)%8 == 4 {
			half = "hi"
		}
		return fmt.Sprintf("args[%d].%s", (off-offArgs)/8, half)
	}
	return fmt.Sprintf("[%d]", off)
}

// limitAddressSpace lowers RLIMIT_AS (soft and hard) to [AddressSpaceLimit].
// It never raises a limit: a lower inherited limit stays.
func limitAddressSpace() error {
	var rl unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_AS, &rl); err != nil {
		return err
	}
	want := uint64(AddressSpaceLimit)
	if rl.Cur <= want && rl.Max <= want {
		return nil
	}
	if rl.Cur > want {
		rl.Cur = want
	}
	if rl.Max > want {
		rl.Max = want
	}
	return unix.Setrlimit(unix.RLIMIT_AS, &rl)
}

// disableCoreDumps makes the process produce no core dump, so that a death by
// a signal (for example the SIGSYS of a forbidden system call) can never write
// the process memory to a core file or hand it to a core_pattern pipe helper
// (M6 slice S3; ADR 0012 section 7, decision A3). Two steps, in this order:
//
//  1. RLIMIT_CORE soft and hard are set to 0. A core_pattern that names a
//     file writes no core when the limit is 0. The hard limit 0 cannot be
//     raised again by the process.
//  2. prctl(PR_SET_DUMPABLE, 0). The kernel's do_coredump returns before it
//     looks at core_pattern when the process is not dumpable, so this also
//     stops a pipe core_pattern, for which the kernel ignores RLIMIT_CORE
//     (only the special value 1 stops a pipe dump). As a side effect the
//     process cannot be attached with ptrace by another process of the same
//     user, and the files under /proc/<pid> become owned by root; the process
//     itself can still read its own /proc/self files.
//
// Both steps are verified by reading the value back, and any failure is an
// error, so [ApplyErr] reports [Failed] and "cdx mcp" refuses to start (fail
// closed). There is no environment-variable opt-out.
//
// Both steps run BEFORE the filter is installed: after the install the filter
// allows prctl only for PR_SET_VMA with PR_SET_VMA_ANON_NAME and does not
// allow setrlimit or prlimit64 at all, so neither call could be made later;
// and neither call needs to stay allowed afterwards, because nothing in the
// server changes these settings again. PR_SET_NO_NEW_PRIVS, which [install]
// sets just before the filter, does not affect either call.
func disableCoreDumps() error {
	if err := unix.Setrlimit(unix.RLIMIT_CORE, &unix.Rlimit{Cur: 0, Max: 0}); err != nil {
		return fmt.Errorf("setrlimit RLIMIT_CORE 0: %w", err)
	}
	var rl unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_CORE, &rl); err != nil {
		return fmt.Errorf("getrlimit RLIMIT_CORE: %w", err)
	}
	if rl.Cur != 0 || rl.Max != 0 {
		return fmt.Errorf("RLIMIT_CORE is %d/%d after the change, want 0/0", rl.Cur, rl.Max)
	}
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		return fmt.Errorf("prctl PR_SET_DUMPABLE 0: %w", err)
	}
	d, err := unix.PrctlRetInt(unix.PR_GET_DUMPABLE, 0, 0, 0, 0)
	if err != nil {
		return fmt.Errorf("prctl PR_GET_DUMPABLE: %w", err)
	}
	if d != 0 {
		return fmt.Errorf("dumpable is %d after PR_SET_DUMPABLE 0, want 0", d)
	}
	return nil
}

// install sets no_new_privs and installs the filter for pid on every thread
// (SECCOMP_FILTER_FLAG_TSYNC). The thread is locked for the two calls so the
// goroutine cannot move between them; the lock is released before returning,
// so the read-back runs on any thread. A filter cannot be removed or loosened
// afterwards, and every thread created later inherits it.
func install(pid uint32) error {
	prog, _ := Program(pid)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("no_new_privs: %w", err)
	}
	fprog := unix.SockFprog{Len: uint16(len(prog)), Filter: &prog[0]}
	// With TSYNC the call returns 0 on success, a positive thread id when
	// that thread could not be synchronized, and -1 with an errno on error.
	r1, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&fprog)))
	runtime.KeepAlive(prog)
	if errno != 0 {
		return fmt.Errorf("seccomp: %w", errno)
	}
	if r1 != 0 {
		return fmt.Errorf("seccomp: thread %d could not be synchronized", r1)
	}
	return nil
}

// Apply confines the process (design note 14.8): memory ceiling, check of
// inherited descriptors, core dumps off and non-dumpable (M6 slice S3),
// filter install, all-threads read-back. Any failure is
// [Failed]; the caller must then print V7 and exit 2 without reading stdin.
// The order matters: every start-up task that needs a forbidden call (the
// rlimit call, the descriptor listing) is done BEFORE the install; the
// read-back uses only calls the filter allows.
func Apply() Outcome {
	o, _ := ApplyErr()
	return o
}

// ApplyErr is [Apply] and also returns the reason when the outcome is
// [Failed]: an error whose text starts with the name of the stage that failed
// ("address space limit", "inherited descriptors", "core dumps off", "filter
// install" or "all-threads read-back") and continues with the underlying cause, errno
// included. The error is for tests and diagnostics only: the process itself
// prints just the one fixed line V7, so nothing of the reason reaches its
// standard error. ApplyErr changes no decision of Apply; Apply is defined as
// its outcome.
func ApplyErr() (Outcome, error) {
	debug.SetMemoryLimit(SoftMemoryLimit)
	if err := limitAddressSpace(); err != nil {
		return Failed, fmt.Errorf("address space limit: %w", err)
	}
	if err := checkDescriptors(); err != nil {
		return Failed, fmt.Errorf("inherited descriptors: %w", err)
	}
	if err := disableCoreDumps(); err != nil {
		return Failed, fmt.Errorf("core dumps off: %w", err)
	}
	if err := install(uint32(os.Getpid())); err != nil {
		return Failed, fmt.Errorf("filter install: %w", err)
	}
	if err := VerifyAllThreads(); err != nil {
		return Failed, fmt.Errorf("all-threads read-back: %w", err)
	}
	return Confined, nil
}
