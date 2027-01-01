// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && arm64

package confine

import (
	"flag"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// Independent BPF oracle for linux/arm64: evaluates the generated BPF program
// with a self-contained interpreter and compares against expectation tables
// written with LITERAL asm-generic/unistd.h (linux/arm64) system-call numbers,
// never from the production constants.

var updateGolden = flag.Bool("update", false, "rewrite testdata/bpf-linux-arm64.golden.txt")

// Literal kernel values (linux/arm64).
const (
	oAuditAarch64 = 0xc00000b7
	oAuditArm     = 0x40000028 // 32-bit ARM compat ABI: must be killed
	oAuditX8664   = 0xc000003e // x86-64 ABI: must be killed
	oRetAllow     = 0x7fff0000
	oRetKill      = 0x80000000
	oRetNosys     = 0x00050000 | 38 // SECCOMP_RET_ERRNO | ENOSYS
	oGoldenPID    = 4242
)

// data is a synthetic struct seccomp_data.
type data struct {
	nr   uint32
	arch uint32
	args [6]uint64
}

func (d data) word(off uint32) (uint32, bool) {
	switch {
	case off == 0:
		return d.nr, true
	case off == 4:
		return d.arch, true
	case off >= 16 && off < 64 && off%4 == 0:
		i := (off - 16) / 8
		if (off-16)%8 == 0 {
			return uint32(d.args[i]), true
		}
		return uint32(d.args[i] >> 32), true
	}
	return 0, false
}

// interpret runs a classic BPF program over d with only the six opcodes the
// generator may use (ld [k] 0x20, jeq 0x15, jge 0x35, jset 0x45, and 0x54,
// ret 0x06).
func interpret(prog []unix.SockFilter, d data) (uint32, error) {
	var a uint32
	pc := 0
	for steps := 0; steps <= len(prog); steps++ {
		if pc < 0 || pc >= len(prog) {
			return 0, fmt.Errorf("pc %d out of range", pc)
		}
		in := prog[pc]
		jump := func(cond bool) error {
			off := in.Jf
			if cond {
				off = in.Jt
			}
			pc = pc + 1 + int(off)
			return nil
		}
		switch in.Code {
		case 0x20:
			w, ok := d.word(in.K)
			if !ok {
				return 0, fmt.Errorf("load from offset %d", in.K)
			}
			a = w
			pc++
		case 0x15:
			_ = jump(a == in.K)
		case 0x35:
			_ = jump(a >= in.K)
		case 0x45:
			_ = jump(a&in.K != 0)
		case 0x54:
			a &= in.K
			pc++
		case 0x06:
			return in.K, nil
		default:
			return 0, fmt.Errorf("opcode %#x not allowed", in.Code)
		}
	}
	return 0, fmt.Errorf("no return")
}

func call(nr uint32, args ...uint64) data {
	d := data{nr: nr, arch: oAuditAarch64}
	copy(d.args[:], args)
	return d
}

func verdict(t *testing.T, prog []unix.SockFilter, d data) uint32 {
	t.Helper()
	r, err := interpret(prog, d)
	if err != nil {
		t.Fatalf("interpret nr %d: %v", d.nr, err)
	}
	return r
}

func name(r uint32) string {
	switch r {
	case oRetAllow:
		return "ALLOW"
	case oRetKill:
		return "KILL"
	case oRetNosys:
		return "ENOSYS"
	}
	return fmt.Sprintf("%#x", r)
}

// oUncond is the set of system calls allowed whatever their arguments on
// linux/arm64, by literal number (33 unconditional + 5 conditional = 38 total).
var oUncond = map[uint32]string{
	19: "eventfd2", 20: "epoll_create1", 21: "epoll_ctl", 22: "epoll_pwait",
	57: "close", 61: "getdents64", 63: "read", 64: "write", 67: "pread64",
	79: "newfstatat", 80: "fstat", 93: "exit", 94: "exit_group", 98: "futex",
	99: "set_robust_list", 101: "nanosleep", 113: "clock_gettime",
	115: "clock_nanosleep", 123: "sched_getaffinity", 124: "sched_yield",
	128: "restart_syscall", 132: "sigaltstack", 134: "rt_sigaction",
	135: "rt_sigprocmask", 139: "rt_sigreturn", 172: "getpid", 178: "gettid",
	215: "munmap", 222: "mmap", 226: "mprotect", 233: "madvise",
	278: "getrandom", 293: "rseq",
}

// TestOracleEveryNumber: every number 0..600 is ALLOW with zero arguments
// exactly when it is in oUncond or openat (56, flags 0 = O_RDONLY); clone3
// (435) is ENOSYS; everything else is KILL. Any non-AArch64 architecture
// (AUDIT_ARCH_ARM 32-bit compat, AUDIT_ARCH_X86_64) always kills.
func TestOracleEveryNumber(t *testing.T) {
	prog, _ := Program(oGoldenPID)
	for nr := uint32(0); nr <= 600; nr++ {
		got := verdict(t, prog, call(nr))
		want := uint32(oRetKill)
		if _, ok := oUncond[nr]; ok {
			want = oRetAllow
		}
		switch nr {
		case 435:
			want = oRetNosys
		case 56: // openat, flags 0: read-only
			want = oRetAllow
		}
		if got != want {
			t.Errorf("nr %d with zero arguments: %s, want %s", nr, name(got), name(want))
		}
		for _, badArch := range []struct {
			label string
			arch  uint32
		}{
			{"arm32", oAuditArm},
			{"x86_64", oAuditX8664},
		} {
			d := call(nr)
			d.arch = badArch.arch
			if got := verdict(t, prog, d); got != oRetKill {
				t.Errorf("%s arch, nr %d: %s, want KILL", badArch.label, nr, name(got))
			}
		}
	}
}

// oDenied is the named denied list on linux/arm64 (literal numbers): none of
// them may be allowed, with any arguments.
var oDenied = map[uint32]string{
	5: "setxattr", 6: "lsetxattr", 7: "fsetxattr", 14: "removexattr", 15: "lremovexattr",
	16: "fremovexattr", 33: "mknodat", 34: "mkdirat", 35: "unlinkat", 36: "symlinkat",
	37: "linkat", 38: "renameat", 39: "umount2", 40: "mount", 41: "pivot_root",
	45: "truncate", 46: "ftruncate", 47: "fallocate", 51: "chroot", 52: "fchmod",
	53: "fchmodat", 54: "fchownat", 55: "fchown", 59: "pipe2", 66: "writev",
	68: "pwrite64", 71: "sendfile", 88: "utimensat", 92: "personality", 97: "unshare",
	105: "init_module", 106: "delete_module", 117: "ptrace", 129: "kill", 130: "tkill",
	138: "rt_sigqueueinfo", 142: "reboot", 198: "socket", 199: "socketpair", 200: "bind",
	201: "listen", 202: "accept", 203: "connect", 206: "sendto", 207: "recvfrom",
	211: "sendmsg", 212: "recvmsg", 217: "add_key", 218: "request_key", 219: "keyctl",
	221: "execve", 224: "swapon", 225: "swapoff", 241: "perf_event_open", 242: "accept4",
	265: "open_by_handle_at", 268: "setns", 270: "process_vm_readv", 271: "process_vm_writev",
	273: "finit_module", 276: "renameat2", 277: "seccomp", 279: "memfd_create", 280: "bpf",
	281: "execveat", 282: "userfaultfd", 285: "copy_file_range", 294: "kexec_file_load",
	424: "pidfd_send_signal", 425: "io_uring_setup", 426: "io_uring_enter",
	427: "io_uring_register", 437: "openat2", 438: "pidfd_getfd",
}

// TestOracleDeniedList: every denied call is killed for zero arguments and
// for all-ones arguments, and the production table shares no number with the
// denied list.
func TestOracleDeniedList(t *testing.T) {
	prog, _ := Program(oGoldenPID)
	for nr, nm := range oDenied {
		for _, a := range []uint64{0, ^uint64(0)} {
			d := call(nr, a, a, a, a, a, a)
			if got := verdict(t, prog, d); got != oRetKill {
				t.Errorf("%s (%d): %s, want KILL", nm, nr, name(got))
			}
		}
		for _, e := range entries {
			if e.nr == nr {
				t.Errorf("denied %s (%d) is in the production allowlist", nm, nr)
			}
		}
	}
	for nr := range oUncond {
		if _, bad := oDenied[nr]; bad {
			t.Errorf("nr %d is both allowed and denied", nr)
		}
	}
}

// TestOracleClone is the clone flag matrix on linux/arm64 (nr 220).
func TestOracleClone(t *testing.T) {
	prog, _ := Program(oGoldenPID)
	const thread = 0xd0f00
	cases := []struct {
		name  string
		flags uint64
		want  uint32
	}{
		{"observed Go 1.27.5 thread flags", thread, oRetAllow},
		{"without SETTLS", thread &^ 0x80000, oRetAllow},
		{"without SYSVSEM", thread &^ 0x40000, oRetAllow},
		{"required bits only", 0x10f00, oRetAllow},
		{"zero flags (fork-like)", 0, oRetKill},
		{"SIGCHLD exit signal only", 17, oRetKill},
		{"no CLONE_THREAD", thread &^ 0x10000, oRetKill},
		{"no CLONE_VM", thread &^ 0x100, oRetKill},
		{"no CLONE_SIGHAND", thread &^ 0x800, oRetKill},
		{"CLONE_VFORK", thread | 0x4000, oRetKill},
		{"CLONE_PARENT", thread | 0x8000, oRetKill},
		{"CLONE_PTRACE", thread | 0x2000, oRetKill},
		{"CLONE_NEWNS", thread | 0x20000, oRetKill},
		{"CLONE_NEWUSER", thread | 0x10000000, oRetKill},
		{"CLONE_NEWPID", thread | 0x20000000, oRetKill},
		{"CLONE_NEWNET", thread | 0x40000000, oRetKill},
		{"CLONE_NEWCGROUP", thread | 0x02000000, oRetKill},
		{"CLONE_PIDFD", thread | 0x1000, oRetKill},
		{"CLONE_UNTRACED", thread | 0x800000, oRetKill},
		{"CLONE_DETACHED (obsolete, not allowed)", thread | 0x400000, oRetKill},
		{"exit signal in the low byte", thread | 17, oRetKill},
		{"high 32 bits set", thread | 1<<32, oRetKill},
		{"0x50f00 without SETTLS is still a thread", 0x50f00, oRetAllow},
		{"glibc pthread_create fallback flags (adds PARENT_SETTID and CHILD_CLEARTID)", 0x3d0f00, oRetAllow},
		{"thread flags with CLONE_PARENT_SETTID", thread | 0x100000, oRetAllow},
		{"thread flags with CLONE_CHILD_CLEARTID", thread | 0x200000, oRetAllow},
		{"glibc flags without CLONE_THREAD", 0x3d0f00 &^ 0x10000, oRetKill},
		{"PARENT_SETTID and CHILD_CLEARTID alone without required thread flags", 0x300000, oRetKill},
	}
	for _, c := range cases {
		if got := verdict(t, prog, call(220, c.flags)); got != c.want {
			t.Errorf("clone %#x (%s): %s, want %s", c.flags, c.name, name(got), name(c.want))
		}
	}
}

// TestOracleTgkill: only this process's own thread-group id passes (nr 131).
func TestOracleTgkill(t *testing.T) {
	prog, _ := Program(oGoldenPID)
	cases := []struct {
		tgid uint64
		want uint32
	}{
		{oGoldenPID, oRetAllow},
		{oGoldenPID + 1, oRetKill},
		{oGoldenPID - 1, oRetKill},
		{0, oRetKill},
		{1, oRetKill},
		{oGoldenPID | 1<<32, oRetKill},
		{^uint64(0), oRetKill},
	}
	for _, c := range cases {
		if got := verdict(t, prog, call(131, c.tgid, 7, 23)); got != c.want {
			t.Errorf("tgkill tgid %#x: %s, want %s", c.tgid, name(got), name(c.want))
		}
	}
	p2, _ := Program(99)
	if verdict(t, p2, call(131, 99)) != oRetAllow || verdict(t, p2, call(131, oGoldenPID)) != oRetKill {
		t.Error("the tgkill constant does not follow the generator pid")
	}
}

// TestOraclePrctlFcntl: the argument matrices of prctl (167) and fcntl (25).
func TestOraclePrctlFcntl(t *testing.T) {
	prog, _ := Program(oGoldenPID)
	const setVMA = 0x53564d41
	for _, c := range []struct {
		opt, sub uint64
		want     uint32
	}{
		{setVMA, 0, oRetAllow},
		{setVMA, 1, oRetKill},
		{38, 1, oRetKill}, // PR_SET_NO_NEW_PRIVS after install
		{22, 2, oRetKill}, // PR_SET_SECCOMP
		{4, 0, oRetKill},  // PR_SET_DUMPABLE
		{0, 0, oRetKill},
		{setVMA | 1<<32, 0, oRetAllow}, // prctl options are int: high bits are not read by the kernel
	} {
		if got := verdict(t, prog, call(167, c.opt, c.sub)); got != c.want {
			t.Errorf("prctl %#x %#x: %s, want %s", c.opt, c.sub, name(got), name(c.want))
		}
	}
	for cmd := uint64(0); cmd < 1100; cmd++ {
		want := uint32(oRetKill)
		switch cmd {
		case 1, 2, 3, 4, 1030: // F_GETFD F_SETFD F_GETFL F_SETFL F_DUPFD_CLOEXEC
			want = oRetAllow
		}
		if got := verdict(t, prog, call(25, 1, cmd)); got != want {
			t.Fatalf("fcntl cmd %d: %s, want %s", cmd, name(got), name(want))
		}
	}
	for _, cmd := range []uint64{0, 6, 8, 1031, 1033} {
		if got := verdict(t, prog, call(25, 1, cmd)); got != oRetKill {
			t.Errorf("fcntl cmd %d: %s, want KILL", cmd, name(got))
		}
	}
}

const goldenPath = "testdata/bpf-linux-arm64.golden.txt"

func goldenHeader() string {
	return "# BPF listing of the seccomp filter of \"cdx mcp\" on linux/arm64.\n" +
		"# Guard-allowlist file: a change needs [GUARD-ALLOWLIST] in the commit and pull request, with every changed line and why.\n" +
		"# generator pid: 4242 (the tgkill constant; the running process uses its own pid)\n" +
		"# go: " + runtime.Version() + "\n" +
		"# regenerate: go test ./internal/confine -run TestBPFGolden -update   (then review every changed instruction)\n" +
		"# columns: index  code jt jf k  decoded instruction  ; note\n"
}

// TestBPFGolden compares the committed listing with the generated one.
func TestBPFGolden(t *testing.T) {
	want := goldenHeader() + Listing(oGoldenPID)
	if *updateGolden {
		if err := os.WriteFile(goldenPath, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatal(err)
	}
	// The Go patch version in the header is informational: compare it
	// without the patch number, and compare every other byte exactly.
	if normalizeGoPatch(string(got)) != normalizeGoPatch(want) {
		gl, wl := strings.Split(string(got), "\n"), strings.Split(want, "\n")
		for i := 0; i < len(gl) || i < len(wl); i++ {
			var a, b string
			if i < len(gl) {
				a = gl[i]
			}
			if i < len(wl) {
				b = wl[i]
			}
			if a != b {
				t.Errorf("golden line %d:\n got  %s\n want %s", i+1, a, b)
			}
		}
		t.Fatal("the BPF golden differs from the generated listing")
	}
	if !sameGoMinor(string(got), runtime.Version()) {
		t.Errorf("the golden header does not name the running Go major and minor version of %s", runtime.Version())
	}
}

// TestProgramShape: the program is shorter than the kernel limit (4096), uses
// only the six opcodes, every jump goes forward and stays inside the program,
// and the last instruction returns.
func TestProgramShape(t *testing.T) {
	prog, notes := Program(oGoldenPID)
	if len(prog) >= 4096 {
		t.Errorf("program has %d instructions", len(prog))
	}
	if len(notes) != len(prog) {
		t.Errorf("%d notes for %d instructions", len(notes), len(prog))
	}
	for i, in := range prog {
		switch in.Code {
		case 0x20, 0x54, 0x06:
		case 0x15, 0x35, 0x45:
			for _, off := range []int{int(in.Jt), int(in.Jf)} {
				if i+1+off >= len(prog) {
					t.Errorf("instruction %d jumps out of the program", i)
				}
			}
		default:
			t.Errorf("instruction %d has opcode %#x", i, in.Code)
		}
		if strings.Contains(Listing(oGoldenPID), "?") && mnemonic(i, in) == "?" {
			t.Errorf("instruction %d is not decoded", i)
		}
	}
	if prog[len(prog)-1].Code != 0x06 {
		t.Error("the last instruction is not a return")
	}
	t.Logf("program length %d instructions", len(prog))
}

// TestOracleOpenat is the write-class matrix on linux/arm64 (nr 56).
// On arm64, O_DIRECTORY is 0x4000, O_NOFOLLOW is 0x8000, and O_TMPFILE is
// 0x404000, so O_TMPFILE &^ O_DIRECTORY is 0x400000 (__O_TMPFILE).
func TestOracleOpenat(t *testing.T) {
	prog, _ := Program(oGoldenPID)
	for _, c := range []struct {
		name  string
		flags uint64
		want  uint32
	}{
		{"O_RDONLY", 0, oRetAllow},
		{"O_RDONLY|O_CLOEXEC (0x80000)", 0x80000, oRetAllow},
		{"O_RDONLY|O_DIRECTORY|O_CLOEXEC|O_NOFOLLOW (0x8c000)", 0x8c000, oRetAllow},
		{"O_DIRECTORY alone (0x4000)", 0x4000, oRetAllow},
		{"O_NOATIME (0x40000)", 0x40000, oRetAllow},
		{"O_WRONLY", 1, oRetKill},
		{"O_RDWR", 2, oRetKill},
		{"access mode 3", 3, oRetKill},
		{"O_CREAT", 0x40, oRetKill},
		{"O_WRONLY|O_CREAT|O_TRUNC", 1 | 0x40 | 0x200, oRetKill},
		{"O_TRUNC", 0x200, oRetKill},
		{"O_APPEND", 0x400, oRetKill},
		{"O_TMPFILE (0x404000)", 0x404000, oRetKill},
		{"__O_TMPFILE without O_DIRECTORY (0x400000)", 0x400000, oRetKill},
		{"O_WRONLY|O_CLOEXEC", 1 | 0x80000, oRetKill},
	} {
		if got := verdict(t, prog, call(56, ^uint64(99), 0, c.flags, 0o600)); got != c.want {
			t.Errorf("openat flags %#x (%s): %s, want %s", c.flags, c.name, name(got), name(c.want))
		}
	}
}
