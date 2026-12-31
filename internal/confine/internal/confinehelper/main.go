// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && (amd64 || arm64)

// Command confinehelper is the helper process of the tests of
// internal/confine (design note docs/design/m4-mcp-readonly.md section 14.10).
// It is built and started only by those tests; nothing else runs it, and it
// is never shipped.
//
// Why a separate program. A seccomp filter cannot be removed, so it must never
// be installed into the "go test" process. And "go test -race" instruments
// the test binary with a runtime that makes system calls the production
// filter does not allow. This program is built WITHOUT the race detector, with
// the same standard-library runtime the real cdx binary uses, and it installs
// exactly the production filter by calling confine.Apply (there is no
// test-only mode of the filter).
//
// Usage (every argument is a plain string; numbers accept 0x and decimal):
//
//	confinehelper confined|plain <operation> [arguments]
//
// "confined" calls confine.Apply first and reports APPLY-FAILED (exit 3) if
// it does not return Confined; "plain" installs nothing (the failing twin: it
// proves a death comes from the filter and not from the helper itself).
//
// Operations:
//
//	raw NR A0 A1 A2 A3 A4 A5   make one raw system call; on return print
//	                           "SURVIVED r1=<n> errno=<n>" and exit 0
//	openat FLAGS PATH          openat(AT_FDCWD, PATH, FLAGS, 0o600)
//	tgkill own|parent SIG      tgkill of this process or of the parent
//	positive                   the positive controls (a Go runtime under the
//	                           filter: 200 locked threads, GC under a memory
//	                           limit, preemption, timers, file reads, ...)
//	soak SECONDS               the same, in a loop, for SECONDS
//	verify                     only confine.VerifyAllThreads: print
//	                           "VERIFY-OK" or "VERIFY-FAILED"
//	notsync                    failing twin of the read-back: install a
//	                           filter on ONE thread without TSYNC, then print
//	                           the read-back result ("VERIFY-FAILED" expected)
//	eperm-exec PROGRAM ARGS    install an outer filter that answers EPERM to
//	                           seccomp(2) and prctl(2), then exec PROGRAM
//	probe                      exit 0 if this environment lets a process
//	                           install a seccomp filter at all, else 1
//	dumpable                   print "DUMPABLE=<prctl PR_GET_DUMPABLE>
//	                           errno=<n> CORE=<soft>/<hard RLIMIT_CORE>"
//	                           (use with "plain": under the filter prctl
//	                           PR_GET_DUMPABLE is itself denied)
//	hold                       print "PID <pid> READY", wait for a line on
//	                           standard input, then print "RELEASED"
//	fsprobe DIR                exercise the workspace reader (mcpfs), the
//	                           safeio readers and the /proc/self listings,
//	                           and print one "FSPROBE ..." line per step
//
// A mode "asis" before "confined" or "plain" ("confinehelper asis confined
// hold") skips the noCoreDumps step below, so the process keeps the core-dump
// settings it inherited and a test sees only what confine.Apply changes.
//
// No core dumps (Refs: Fix5-apport). Before anything else, main makes this
// process non-dumpable: setrlimit(RLIMIT_CORE, 0/0), then
// prctl(PR_SET_DUMPABLE, 0). Many attempts of the tests end with a
// deliberate death by SIGSYS (SECCOMP_RET_KILL_PROCESS), and SIGSYS is a
// core-dumping signal, so the kernel runs do_coredump for every one of them.
// On Ubuntu, kernel.core_pattern is a pipe ("|/usr/share/apport/apport ..."):
// for a pipe pattern the kernel ignores RLIMIT_CORE (only the special value 1
// stops it), starts one apport process per death, and feeds it the core. On
// a GitHub-hosted runner the kernel-run tests start dozens of such deaths
// within seconds; the resulting 23 to 35 apport processes (about 100 MB
// each) drove the load to about 97, free memory to about 250 MB and swap to
// about 3 GB, which matches the runner overload behind the exit-143 kills.
// do_coredump (fs/coredump.c) returns before it looks at core_pattern when
// the process is not dumpable (__get_dumpable == 0), so with PR_SET_DUMPABLE
// 0 no core is produced and no pipe helper is started. fs.suid_dumpable does
// not undo this: it is applied only when exec changes the credentials (a
// setuid program), never to an explicit PR_SET_DUMPABLE 0. RLIMIT_CORE 0 is
// set as well so that a file core_pattern ("core", "/tmp/core.%e.%p") never
// writes a file either. Both are set BEFORE confine.Apply because the
// production filter denies prctl other than PR_SET_VMA after the install.
// Neither changes the filter or a test verdict: a death by SIGSYS is still a
// death by SIGSYS (only the WCOREDUMP bit of the wait status goes away, and
// the tests now require it to be absent). Only this test-only helper does
// this. Since M6 slice S3 the production confine.Apply makes the same two
// settings itself, before the filter; the helper keeps its own step because
// its "plain" mode never calls Apply. With the mode "asis" the helper skips
// this step. exec resets the dumpable flag, so
// a program started by "eperm-exec" is dumpable again (it is not expected to
// die by a signal).
//
// Only the standard library and internal/confine are used; the numbers of the
// system calls are written as literals on purpose, so the helper does not
// share the production table's constants.
package main

import (
	"bufio"
	"crypto/rand"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/spinnaker-wind/canton-dx/internal/confine"
	"github.com/spinnaker-wind/canton-dx/internal/mcpfs"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
)

func num(s string) uintptr {
	n, err := strconv.ParseUint(s, 0, 64)
	if err != nil {
		fmt.Fprintln(os.Stderr, "bad number", s)
		os.Exit(64)
	}
	return uintptr(n)
}

func main() {
	if len(os.Args) < 3 {
		os.Exit(64)
	}
	mode, op, args := os.Args[1], os.Args[2], os.Args[3:]
	// Mode "asis": the helper leaves its inherited core-dump settings alone
	// (no noCoreDumps), so a test can observe what confine.Apply itself does
	// to RLIMIT_CORE and to the dumpable flag (M6 slice S3). The second
	// argument is then the real mode, "confined" or "plain".
	if mode == "asis" {
		if len(os.Args) < 4 {
			os.Exit(64)
		}
		mode, op, args = os.Args[2], os.Args[3], os.Args[4:]
	} else if err := noCoreDumps(); err != nil {
		fmt.Fprintln(os.Stderr, "NOCORE-FAILED", err)
		os.Exit(65)
	}
	switch op {
	case "probe":
		os.Exit(probe())
	case "eperm-exec":
		epermExec(args)
	}
	if mode == "confined" {
		if o, err := confine.ApplyErr(); o != confine.Confined {
			// The reason names the stage and the cause, and the descriptor
			// table is listed, so that a failure on a CI runner can be read
			// from the log. The production binary prints none of this.
			fmt.Printf("APPLY-FAILED %v: %v\n", o, err)
			fmt.Print(descriptorTable())
			os.Exit(3)
		}
	}
	switch op {
	case "raw":
		var a [7]uintptr
		for i := range a {
			if i < len(args) {
				a[i] = num(args[i])
			}
		}
		r1, _, e := syscall.RawSyscall6(a[0], a[1], a[2], a[3], a[4], a[5], a[6])
		fmt.Printf("SURVIVED r1=%d errno=%d\n", int64(r1), int(e))
	case "openat":
		p, _ := syscall.BytePtrFromString(args[1])
		minusDefault := ^uintptr(99) // AT_FDCWD is -100
		r1, _, e := syscall.RawSyscall6(nrOpenat, minusDefault, uintptr(unsafe.Pointer(p)), num(args[0]), 0o600, 0, 0)
		fmt.Printf("SURVIVED r1=%d errno=%d\n", int64(r1), int(e))
	case "tgkill":
		pid := os.Getpid()
		if args[0] == "parent" {
			pid = os.Getppid()
		}
		r1, _, e := syscall.RawSyscall(nrTgkill, uintptr(pid), uintptr(pid), num(args[1]))
		fmt.Printf("SURVIVED r1=%d errno=%d\n", int64(r1), int(e))
	case "positive":
		positive(args[0], 1)
		fmt.Println("OK")
	case "soak":
		end := time.Now().Add(time.Duration(num(args[1])) * time.Second)
		rounds := 0
		for time.Now().Before(end) {
			positive(args[0], 1)
			rounds++
		}
		fmt.Println("OK rounds", rounds)
	case "dumpable":
		// prctl(PR_GET_DUMPABLE=3): 0 means not dumpable. Plain mode only.
		d, _, e := syscall.RawSyscall6(nrPrctl, 3, 0, 0, 0, 0, 0)
		var rl syscall.Rlimit
		if err := syscall.Getrlimit(syscall.RLIMIT_CORE, &rl); err != nil {
			fmt.Println("GETRLIMIT-FAILED", err)
			os.Exit(1)
		}
		fmt.Printf("DUMPABLE=%d errno=%d CORE=%d/%d\n", int64(d), int(e), rl.Cur, rl.Max)
	case "hold":
		// Print this process id and READY, then wait for one line on
		// standard input (or its end) before exiting, so that the parent
		// test can inspect this process through /proc/<pid> while it is
		// alive and, in confined mode, after confine.Apply.
		fmt.Printf("PID %d READY\n", os.Getpid())
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		fmt.Println("RELEASED")
	case "fsprobe":
		fsprobe(args[0])
	case "verify":
		verify()
	case "notsync":
		notsync()
	default:
		os.Exit(64)
	}
}

// noCoreDumps makes this process produce no core dump and start no core
// pipe helper (apport) when it dies by a signal: RLIMIT_CORE soft and hard 0,
// then prctl(PR_SET_DUMPABLE=4, SUID_DUMP_DISABLE=0). See "No core dumps" in
// the package comment for why both, and why before confine.Apply. The numbers
// are literals for the same reason as everywhere else in this helper.
func noCoreDumps() error {
	if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{Cur: 0, Max: 0}); err != nil {
		return fmt.Errorf("setrlimit RLIMIT_CORE 0: %w", err)
	}
	if _, _, e := syscall.RawSyscall6(nrPrctl, 4, 0, 0, 0, 0, 0); e != 0 {
		return fmt.Errorf("prctl PR_SET_DUMPABLE 0: %w", e)
	}
	return nil
}

// descriptorTable lists /proc/self/fd with the link target and the open
// flags of every descriptor, one line each, for the APPLY-FAILED report.
func descriptorTable() string {
	var b strings.Builder
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return "FD ? cannot list /proc/self/fd: " + err.Error() + "\n"
	}
	for _, e := range entries {
		target, _ := os.Readlink("/proc/self/fd/" + e.Name())
		flags := "?"
		if info, err := os.ReadFile("/proc/self/fdinfo/" + e.Name()); err == nil {
			for _, line := range strings.Split(string(info), "\n") {
				if v, ok := strings.CutPrefix(line, "flags:"); ok {
					flags = strings.TrimSpace(v)
				}
			}
		}
		fmt.Fprintf(&b, "FD %s -> %s flags %s\n", e.Name(), target, flags)
	}
	return b.String()
}

func verify() {
	if err := confine.VerifyAllThreads(); err != nil {
		fmt.Println("VERIFY-FAILED")
		return
	}
	fmt.Println("VERIFY-OK")
}

// sink keeps the allocations of the positive controls alive long enough.
var sink [][]byte

// positive exercises the Go runtime the way a long-running server does, under
// the filter: thread creation (200 goroutines that lock their threads),
// read-only file reads and directory reads, writes to standard output, timers,
// the collector under a small memory limit, the scavenger returning memory,
// signal preemption (busy loops longer than the number of processors), and
// different GOMAXPROCS values (design note 14.10 (c), leftover R3-4). file is
// a regular file to read. A kill by the filter ends the process with SIGSYS,
// which the test reports.
func positive(file string, _ int) {
	debug.SetMemoryLimit(48 << 20)
	var wg sync.WaitGroup
	for _, procs := range []int{1, 64, 4} {
		runtime.GOMAXPROCS(procs)
		for i := 0; i < 200; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				runtime.LockOSThread()
				if i%2 == 0 {
					defer runtime.UnlockOSThread() // half end their thread, half return it
				}
				if _, err := os.ReadFile(file); err != nil {
					fmt.Println("READ-FAILED")
				}
				time.Sleep(time.Millisecond)
				var b [16]byte
				_, _ = rand.Read(b[:])
			}(i)
		}
		wg.Wait()
		// Preemption: more busy loops than processors, no function calls inside.
		stop := time.Now().Add(60 * time.Millisecond)
		for i := 0; i < procs+2 && i < 70; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				x := 0
				for time.Now().Before(stop) {
					for j := 0; j < 100000; j++ {
						x += j
					}
				}
				_ = x
			}()
		}
		wg.Wait()
		// The collector and the scavenger under a small memory limit.
		for i := 0; i < 20; i++ {
			sink = append(sink, make([]byte, 4<<20))
			if len(sink) > 6 {
				sink = nil
			}
			runtime.GC()
		}
		sink = nil
		debug.FreeOSMemory()
		t := time.NewTicker(2 * time.Millisecond)
		<-t.C
		<-t.C
		t.Stop()
		<-time.After(3 * time.Millisecond)
		if es, err := os.ReadDir("/proc/self/task"); err != nil || len(es) == 0 {
			fmt.Println("READDIR-FAILED")
		}
		if _, err := os.Stat(file); err != nil {
			fmt.Println("STAT-FAILED")
		}
		if r, err := os.OpenRoot("/proc/self"); err == nil {
			if f, err := r.Open("status"); err == nil {
				_ = f.Close()
			}
			_ = r.Close()
		}
		_, _ = fmt.Fprintln(os.Stdout, "round done, procs", procs)
	}
}

// sockFilter and sockFprog are the kernel's structures, declared here so that
// the helper does not import golang.org/x/sys (only internal/confine may).
type sockFilter struct {
	code   uint16
	jt, jf uint8
	k      uint32
}
type sockFprog struct {
	n      uint16
	filter *sockFilter
}

// installRaw installs a filter on the calling thread (flags is 0 or 1 for
// TSYNC) after setting no_new_privs; it returns the raw result.
func installRaw(prog []sockFilter, flags uintptr) (uintptr, syscall.Errno) {
	if _, _, e := syscall.RawSyscall6(nrPrctl, 38, 1, 0, 0, 0, 0); e != 0 {
		return 0, e
	}
	fp := sockFprog{n: uint16(len(prog)), filter: &prog[0]}
	r1, _, e := syscall.RawSyscall(nrSeccomp, 1, flags, uintptr(unsafe.Pointer(&fp)))
	runtime.KeepAlive(prog)
	return r1, e
}

// probe reports whether a filter that allows everything can be installed.
func probe() int {
	prog := []sockFilter{{code: 0x06, k: 0x7fff0000}}
	if r1, e := installRaw(prog, 1); e != 0 || r1 != 0 {
		return 1
	}
	return 0
}

// notsync is the failing twin of the all-threads read-back: a filter that
// allows everything is installed on one locked thread WITHOUT TSYNC, while
// other threads exist. The read-back must notice them.
func notsync() {
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runtime.LockOSThread()
			<-stop
		}()
	}
	time.Sleep(50 * time.Millisecond)
	runtime.LockOSThread()
	prog := []sockFilter{{code: 0x06, k: 0x7fff0000}}
	if r1, e := installRaw(prog, 0); e != 0 || r1 != 0 {
		fmt.Println("INSTALL-FAILED")
		os.Exit(1)
	}
	verify()
	close(stop)
	wg.Wait()
}

// epermExec installs an outer filter that answers EPERM to seccomp (317) and
// prctl (157) and allows everything else, then replaces the process with the
// program. The program inherits the filter, so its own attempt to set
// no_new_privs or to install a filter fails, which is how the hard-start
// proof (f) makes "cdx mcp" fail to confine itself.
func epermExec(args []string) {
	const eperm = 1
	retErrno := uint32(0x00050000 | eperm)
	prog := []sockFilter{
		{code: 0x20, k: 0},                       // ld nr
		{code: 0x15, jt: 0, jf: 1, k: nrSeccomp}, // jeq seccomp
		{code: 0x06, k: retErrno},                // ret EPERM
		{code: 0x15, jt: 0, jf: 1, k: nrPrctl},   // jeq prctl
		{code: 0x06, k: retErrno},                // ret EPERM
		{code: 0x06, k: 0x7fff0000},              // ret ALLOW
	}
	runtime.LockOSThread()
	if r1, e := installRaw(prog, 1); e != 0 || r1 != 0 {
		os.Exit(1)
	}
	if err := syscall.Exec(args[0], args, os.Environ()); err != nil {
		os.Exit(1)
	}
}

// fsprobe exercises, in this process, the file access that "cdx mcp" uses
// while it serves: the workspace of internal/mcpfs (opened with the
// production reader mcpfs.SafeReader), the readers of internal/safeio, and
// the /proc/self listings that internal/confine itself reads. Every step
// prints "FSPROBE <step> OK" or "FSPROBE <step> FAILED <reason>". dir holds
// the file probe.txt.
func fsprobe(dir string) {
	step := func(name string, err error) {
		if err != nil {
			fmt.Fprintf(os.Stderr, "FSPROBE %s FAILED %v\n", name, err)
			return
		}
		fmt.Fprintf(os.Stderr, "FSPROBE %s OK\n", name)
	}
	ws, err := mcpfs.Open(dir, mcpfs.SafeReader)
	step("mcpfs-open", err)
	if err == nil {
		data, err := ws.ReadFile("probe.txt", 1<<20)
		if err == nil && string(data) != "probe\n" {
			err = fmt.Errorf("unexpected content %q", data)
		}
		step("mcpfs-read", err)
	}
	data, err := safeio.ReadFile(dir, "probe.txt", 1<<20)
	if err == nil && string(data) != "probe\n" {
		err = fmt.Errorf("unexpected content %q", data)
	}
	step("safeio-read", err)
	data, err = safeio.ReadFileNoHardLink(dir, "probe.txt", 1<<20)
	if err == nil && string(data) != "probe\n" {
		err = fmt.Errorf("unexpected content %q", data)
	}
	step("safeio-read-no-hard-link", err)
	for _, p := range []string{"/proc/self/fd", "/proc/self/fdinfo", "/proc/self/task"} {
		es, err := os.ReadDir(p)
		if err == nil && len(es) == 0 {
			err = fmt.Errorf("empty listing")
		}
		step("list "+p, err)
	}
	_, err = os.ReadFile("/proc/self/fdinfo/1")
	step("read /proc/self/fdinfo/1", err)
	// No os.Readlink of /proc/self/fd/N here: the filter does not allow
	// readlink or readlinkat (the descriptor check that uses readlink runs
	// before the install), so such a call would end the process with SIGSYS.
	if r, err := os.OpenRoot("/proc/self"); err != nil {
		step("openroot /proc/self", err)
	} else {
		f, err := r.Open("status")
		if err == nil {
			_ = f.Close()
		}
		_ = r.Close()
		step("openroot /proc/self", err)
	}
}
