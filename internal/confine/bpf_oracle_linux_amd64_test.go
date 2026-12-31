// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && amd64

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

// Proof (a) of design note section 14.10: the generated BPF program is
// evaluated by a tiny interpreter written here, independently of the
// generator, and its answers are compared with expectation tables that were
// written from the design (sections 14.3 to 14.6) with LITERAL amd64 system
// call numbers, never from the production constants. The committed golden
// listing is checked instruction by instruction against the same program.

var updateGolden = flag.Bool("update", false, "rewrite testdata/bpf-linux-amd64.golden.txt")

// Literal kernel values (linux/amd64).
const (
	oAuditX8664 = 0xc000003e
	oAuditI386  = 0x40000003
	oRetAllow   = 0x7fff0000
	oRetKill    = 0x80000000
	oRetNosys   = 0x00050000 | 38 // SECCOMP_RET_ERRNO | ENOSYS
	oX32        = 0x40000000
	oGoldenPID  = 4242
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
// ret 0x06). It refuses a backward or out-of-range jump and stops after
// len(prog)+1 steps.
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
	d := data{nr: nr, arch: oAuditX8664}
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

// oUncond is the set of system calls allowed whatever their arguments, by
// literal number (design note 14.7 result; see the review rows there).
var oUncond = map[uint32]string{
	0: "read", 1: "write", 3: "close", 5: "fstat", 9: "mmap", 10: "mprotect", 11: "munmap",
	13: "rt_sigaction", 14: "rt_sigprocmask", 15: "rt_sigreturn", 17: "pread64", 24: "sched_yield",
	28: "madvise", 35: "nanosleep", 39: "getpid", 60: "exit", 131: "sigaltstack", 186: "gettid",
	202: "futex", 217: "getdents64", 219: "restart_syscall", 228: "clock_gettime", 230: "clock_nanosleep",
	231: "exit_group", 233: "epoll_ctl", 262: "newfstatat", 273: "set_robust_list", 281: "epoll_pwait",
	290: "eventfd2", 291: "epoll_create1", 318: "getrandom", 334: "rseq", 204: "sched_getaffinity",
}

// TestOracleEveryNumber: every number 0..600 is ALLOW with zero arguments
// exactly when it is in the unconditional set or is a conditional call whose
// zero arguments pass (openat 0 is read-only; the others do not pass with
// zero arguments); clone3 (435) is ENOSYS; everything else is KILL.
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
		case 257: // openat, flags 0: read-only
			want = oRetAllow
		}
		if got != want {
			t.Errorf("nr %d with zero arguments: %s, want %s", nr, name(got), name(want))
		}
		// The same number in the x32 ABI always kills, even clone3.
		if got := verdict(t, prog, call(nr|oX32)); got != oRetKill {
			t.Errorf("x32 nr %d: %s, want KILL", nr, name(got))
		}
		// Another architecture always kills.
		d := call(nr)
		d.arch = oAuditI386
		if got := verdict(t, prog, d); got != oRetKill {
			t.Errorf("i386 arch, nr %d: %s, want KILL", nr, name(got))
		}
	}
}

// oDenied is the named denied list of design note 14.4 and 14.6 (literal
// numbers): none of them may be allowed, with any arguments.
var oDenied = map[uint32]string{
	2: "open", 18: "pwrite64", 20: "writev", 22: "pipe", 40: "sendfile", 41: "socket", 42: "connect",
	43: "accept", 44: "sendto", 45: "recvfrom", 46: "sendmsg", 47: "recvmsg", 49: "bind", 50: "listen",
	53: "socketpair", 57: "fork", 58: "vfork", 59: "execve", 62: "kill", 76: "truncate", 77: "ftruncate",
	82: "rename", 83: "mkdir", 84: "rmdir", 85: "creat", 86: "link", 87: "unlink", 88: "symlink",
	90: "chmod", 91: "fchmod", 92: "chown", 93: "fchown", 94: "lchown", 101: "ptrace", 129: "rt_sigqueueinfo",
	132: "utime", 133: "mknod", 135: "personality", 155: "pivot_root", 161: "chroot", 165: "mount",
	166: "umount2", 167: "swapon", 168: "swapoff", 169: "reboot", 175: "init_module", 176: "delete_module",
	188: "setxattr", 189: "lsetxattr", 190: "fsetxattr", 197: "removexattr", 198: "lremovexattr",
	199: "fremovexattr", 200: "tkill", 235: "utimes", 246: "kexec_load", 248: "add_key", 249: "request_key",
	250: "keyctl", 258: "mkdirat", 259: "mknodat", 260: "fchownat", 261: "futimesat", 263: "unlinkat",
	264: "renameat", 265: "linkat", 266: "symlinkat", 268: "fchmodat", 272: "unshare", 280: "utimensat",
	284: "fallocate", 288: "accept4", 293: "pipe2", 298: "perf_event_open", 304: "open_by_handle_at",
	308: "setns", 310: "process_vm_readv", 311: "process_vm_writev", 313: "finit_module", 316: "renameat2",
	317: "seccomp", 319: "memfd_create", 320: "kexec_file_load", 321: "bpf", 322: "execveat",
	323: "userfaultfd", 326: "copy_file_range", 425: "io_uring_setup", 426: "io_uring_enter",
	427: "io_uring_register", 437: "openat2", 424: "pidfd_send_signal", 438: "pidfd_getfd",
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

// TestOracleClone is the clone flag matrix. Thread flags of the Go runtime:
// 0xd0f00 = CLONE_VM|FS|FILES|SIGHAND|THREAD|SYSVSEM|SETTLS. Required:
// VM|FS|FILES|SIGHAND|THREAD = 0x10f00.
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
		{"plan's 0x50f00 without SETTLS is still a thread", 0x50f00, oRetAllow},
		{"glibc pthread_create fallback flags (adds PARENT_SETTID and CHILD_CLEARTID)", 0x3d0f00, oRetAllow},
		{"thread flags with CLONE_PARENT_SETTID", thread | 0x100000, oRetAllow},
		{"thread flags with CLONE_CHILD_CLEARTID", thread | 0x200000, oRetAllow},
		{"glibc flags without CLONE_THREAD", 0x3d0f00 &^ 0x10000, oRetKill},
		{"PARENT_SETTID and CHILD_CLEARTID alone without required thread flags", 0x300000, oRetKill},
	}
	for _, c := range cases {
		if got := verdict(t, prog, call(56, c.flags)); got != c.want {
			t.Errorf("clone %#x (%s): %s, want %s", c.flags, c.name, name(got), name(c.want))
		}
	}
}

// TestOracleTgkill: only this process's own thread-group id passes.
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
		if got := verdict(t, prog, call(234, c.tgid, 7, 23)); got != c.want {
			t.Errorf("tgkill tgid %#x: %s, want %s", c.tgid, name(got), name(c.want))
		}
	}
	// Another generator pid moves the constant.
	p2, _ := Program(99)
	if verdict(t, p2, call(234, 99)) != oRetAllow || verdict(t, p2, call(234, oGoldenPID)) != oRetKill {
		t.Error("the tgkill constant does not follow the generator pid")
	}
}

// TestOraclePrctlArchPrctlFcntl: the argument matrices of prctl, arch_prctl
// and fcntl.
func TestOraclePrctlArchPrctlFcntl(t *testing.T) {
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
		if got := verdict(t, prog, call(157, c.opt, c.sub)); got != c.want {
			t.Errorf("prctl %#x %#x: %s, want %s", c.opt, c.sub, name(got), name(c.want))
		}
	}
	for _, c := range []struct {
		code uint64
		want uint32
	}{
		{0x1002, oRetAllow}, // ARCH_SET_FS
		{0x1001, oRetKill},  // ARCH_SET_GS
		{0x1003, oRetKill},  // ARCH_GET_FS
		{0x1004, oRetKill},
		{0x3001, oRetKill}, // ARCH_GET_CPUID
		{0, oRetKill},
	} {
		if got := verdict(t, prog, call(158, c.code)); got != c.want {
			t.Errorf("arch_prctl %#x: %s, want %s", c.code, name(got), name(c.want))
		}
	}
	for cmd := uint64(0); cmd < 1100; cmd++ {
		want := uint32(oRetKill)
		switch cmd {
		case 1, 2, 3, 4, 1030: // F_GETFD F_SETFD F_GETFL F_SETFL F_DUPFD_CLOEXEC
			want = oRetAllow
		}
		if got := verdict(t, prog, call(72, 1, cmd)); got != want {
			t.Fatalf("fcntl cmd %d: %s, want %s", cmd, name(got), name(want))
		}
	}
	// F_DUPFD (0), F_SETLK (6), F_SETOWN (8), F_SETPIPE_SZ (1031), F_ADD_SEALS (1033).
	for _, cmd := range []uint64{0, 6, 8, 1031, 1033} {
		if got := verdict(t, prog, call(72, 1, cmd)); got != oRetKill {
			t.Errorf("fcntl cmd %d: %s, want KILL", cmd, name(got))
		}
	}
}

const goldenPath = "testdata/bpf-linux-amd64.golden.txt"

func goldenHeader() string {
	return "# BPF listing of the seccomp filter of \"cdx mcp\" on linux/amd64 (M4 slice S10; design note section 14).\n" +
		"# Guard-allowlist file: a change needs [GUARD-ALLOWLIST] in the commit and pull request, with every changed line and why.\n" +
		"# generator pid: 4242 (the tgkill constant; the running process uses its own pid)\n" +
		"# go: " + runtime.Version() + "\n" +
		"# kernel of the allowlist spike (informational): 6.12.115+\n" +
		"# regenerate: go test ./internal/confine -run TestBPFGolden -update   (then review every changed instruction)\n" +
		"# columns: index  code jt jf k  decoded instruction  ; note\n"
}

// TestBPFGolden compares the committed listing with the generated one. The
// header carries the Go version, so a toolchain bump fails here and forces a
// review of the allowlist (independent security review R3-4).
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

// TestOracleOpenat is the write-class matrix of design note 14.6 (commit 3 of
// S10): openat is allowed only when the flags word has none of O_WRONLY (1),
// O_RDWR (2), O_CREAT (0x40), O_TRUNC (0x200), O_APPEND (0x400) and
// __O_TMPFILE (0x400000).
func TestOracleOpenat(t *testing.T) {
	prog, _ := Program(oGoldenPID)
	for _, c := range []struct {
		name  string
		flags uint64
		want  uint32
	}{
		{"O_RDONLY", 0, oRetAllow},
		{"O_RDONLY|O_CLOEXEC (observed 0x80000)", 0x80000, oRetAllow},
		{"O_RDONLY|O_DIRECTORY|O_CLOEXEC|O_NOFOLLOW (observed 0xa0800)", 0xa0800, oRetAllow},
		{"O_DIRECTORY alone", 0x10000, oRetAllow},
		{"O_NOATIME", 0x40000, oRetAllow},
		{"O_WRONLY", 1, oRetKill},
		{"O_RDWR", 2, oRetKill},
		{"access mode 3", 3, oRetKill},
		{"O_CREAT", 0x40, oRetKill},
		{"O_WRONLY|O_CREAT|O_TRUNC", 1 | 0x40 | 0x200, oRetKill},
		{"O_TRUNC", 0x200, oRetKill},
		{"O_APPEND", 0x400, oRetKill},
		{"O_TMPFILE (0x410000)", 0x410000, oRetKill},
		{"__O_TMPFILE without O_DIRECTORY", 0x400000, oRetKill},
		{"O_WRONLY|O_CLOEXEC", 1 | 0x80000, oRetKill},
	} {
		if got := verdict(t, prog, call(257, ^uint64(99), 0, c.flags, 0o600)); got != c.want {
			t.Errorf("openat flags %#x (%s): %s, want %s", c.flags, c.name, name(got), name(c.want))
		}
	}
}
