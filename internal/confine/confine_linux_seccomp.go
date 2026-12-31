// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && (amd64 || arm64)

package confine

// Shared seccomp-BPF generator, condition blocks, install sequence, and
// [Apply] for linux/amd64 and linux/arm64. Architecture-specific preamble
// checks (AUDIT_ARCH_* and, on amd64, x32 rejection), any architecture-only
// argument condition, and the system-call allowlist table live in
// confine_linux_amd64.go and confine_linux_arm64.go.
//
// Only this package imports golang.org/x/sys/unix (guard G1; the module is
// already in go.sum, so no dependency is added).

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
	// kArchPrctl: arch_prctl with ARCH_SET_FS only (amd64 only: the runtime
	// sets the thread-local-storage base of a new thread). Not used on arm64.
	kArchPrctl
	// kFcntl: fcntl with one of five harmless commands.
	kFcntl
)

// entry is one allowed system call.
type entry struct {
	// nr is the target architecture's system-call number.
	nr uint32
	// name is the call's name, for the listing.
	name string
	// why is "observed" or "margin: <reason>".
	why string
	// k is the argument condition.
	k kind
}

// The thread-creation flags on Linux (identical numeric values on amd64 and
// arm64):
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
// O_DIRECTORY half, so either half of an O_TMPFILE request is caught while
// read-only directory opens such as os.OpenRoot stay allowed). On both amd64
// (O_DIRECTORY=0x10000, O_TMPFILE=0x410000) and arm64 (O_DIRECTORY=0x4000,
// O_TMPFILE=0x404000), O_TMPFILE &^ O_DIRECTORY evaluates to 0x400000, and
// openatWriteMask evaluates to 0x400643.
const openatWriteMask = 3 | unix.O_CREAT | unix.O_TRUNC | unix.O_APPEND | (unix.O_TMPFILE &^ unix.O_DIRECTORY)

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
	default:
		return archCondBlock(k)
	}
}

// Program returns the complete filter for a process id, with a note for every
// instruction. The process id appears only in the tgkill condition.
func Program(pid uint32) ([]unix.SockFilter, []string) {
	a := &asm{}
	archPreamble(a)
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
