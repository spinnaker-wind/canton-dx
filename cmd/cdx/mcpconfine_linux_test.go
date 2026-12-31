// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux && (amd64 || arm64)

package main

// Black-box proofs of the kernel confinement of the real "cdx mcp" binary
// (M4 slice S10; design note docs/design/m4-mcp-readonly.md section 14.10,
// proofs (e) and (f)). Nothing here uses a test-only switch of the binary:
// the server is started the way a client starts it, and the kernel's own
// records in /proc are read from outside.

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// confineSweep is a short session that exercises every tool once, in the
// handshake protocol family.
func confineSweep() []string {
	return []string{
		procInit,
		procInited,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
		procCall("3", "cdx_explain_error", `{"code":"CONTRACT_NOT_FOUND"}`, ""),
		procCall("4", "cdx_get_schema", `{"name":"scenario"}`, ""),
		procCall("5", "cdx_scaffold_plan", `{"template":"basic"}`, ""),
	}
}

// statusFields reads the named fields of a /proc status file.
func statusFields(t *testing.T, path string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok {
			out[k] = strings.TrimSpace(v)
		}
	}
	return out
}

// TestMcpProcessConfined is proof (e): after a sweep, every thread of the
// real server shows Seccomp: 2, NoNewPrivs: 1 and exactly one more seccomp
// filter than the test process itself had before starting it; no
// descriptor is a socket; every descriptor above 2 is one of the runtime's
// own (eventpoll, eventfd) or is open read-only; and the server has no child
// process.
func TestMcpProcessConfined(t *testing.T) {
	ws := t.TempDir()
	markInheritedCloexec()

	// Baseline: how many seccomp filters THIS test process already carries.
	// A child inherits every filter of its parent, and a container runtime
	// (Docker's default profile, for one) installs a filter of its own into
	// every process it starts. So inside the bare ubuntu:24.04 container of
	// quickstart-verify the test process starts with Seccomp_filters 1, and
	// the confined server shows 2, not 1. What proof (e) must show is that
	// cdx mcp added exactly ONE filter of its own, so the expected count is
	// the baseline plus one. Seccomp_filters exists since Linux 5.9; on an
	// older kernel the field is absent and the count is not checked, as before.
	base := statusFields(t, "/proc/self/status")
	if base == nil {
		t.Fatal("cannot read /proc/self/status for the baseline")
	}
	baseFilters, haveBase := 0, false
	if v, ok := base["Seccomp_filters"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil {
			t.Fatalf("own Seccomp_filters %q is not a number: %v", v, err)
		}
		baseFilters, haveBase = n, true
	}
	wantFilters := strconv.Itoa(baseFilters + 1)
	t.Logf("baseline Seccomp_filters of the test process: %d (field present: %v); want %s in the server", baseFilters, haveBase, wantFilters)

	cmd := exec.Command(procBinary(t), "mcp", "--workspace", ws)
	cmd.Env = []string{}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	so, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	// syncBuffer, not bytes.Buffer: the failure path below reads the captured
	// standard error while the copier goroutine of os/exec may still be
	// writing it (the race detector reported exactly that on the runner).
	var se syncBuffer
	cmd.Stderr = &se
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	lines := make(chan string, 64)
	go func() {
		rd := bufio.NewReaderSize(so, 1<<20)
		for {
			l, err := rd.ReadString('\n')
			if l != "" {
				lines <- strings.TrimRight(l, "\n")
			}
			if err != nil {
				close(lines)
				return
			}
		}
	}()
	answers := 0
	for _, m := range confineSweep() {
		if _, err := in.Write([]byte(m + "\n")); err != nil {
			t.Fatalf("write: %v", err)
		}
		if !strings.Contains(m, `"id":`) {
			continue
		}
		select {
		case _, ok := <-lines:
			if !ok {
				t.Fatalf("server closed stdout; stderr %q", se.String())
			}
			answers++
		case <-time.After(10 * time.Second):
			t.Fatal("no answer within 10 s")
		}
	}
	if answers < 5 {
		t.Errorf("only %d answers", answers)
	}

	// Threads.
	tasks, err := os.ReadDir("/proc/" + strconv.Itoa(pid) + "/task")
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) == 0 {
		t.Fatal("no threads")
	}
	for _, task := range tasks {
		f := statusFields(t, "/proc/"+strconv.Itoa(pid)+"/task/"+task.Name()+"/status")
		if f == nil {
			continue // ended meanwhile
		}
		if f["Seccomp"] != "2" || f["NoNewPrivs"] != "1" {
			t.Errorf("thread %s: Seccomp %q NoNewPrivs %q, want 2 and 1", task.Name(), f["Seccomp"], f["NoNewPrivs"])
		}
		if v, ok := f["Seccomp_filters"]; ok && haveBase && v != wantFilters {
			t.Errorf("thread %s: Seccomp_filters %q, want %s (baseline %d + 1)", task.Name(), v, wantFilters, baseFilters)
		}
		if kids, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/task/" + task.Name() + "/children"); err == nil && strings.TrimSpace(string(kids)) != "" {
			t.Errorf("thread %s has children: %q", task.Name(), kids)
		}
	}
	t.Logf("threads checked: %d", len(tasks))

	// Non-dumpable and core dumps off (M6 slice S3). When the test is not
	// root this also shows that /proc/<pid>/fd is hidden, so the descriptor
	// scan below can run only as root; see nondumpable_linux_test.go
	// for how the descriptor claims are kept otherwise.
	fdVisible := requireServerNonDumpable(t, pid)
	requireInheritedSocketRefused(t)

	// Descriptors.
	fdDir := "/proc/" + strconv.Itoa(pid) + "/fd"
	fds, err := []fs.DirEntry(nil), error(nil)
	if fdVisible {
		fds, err = os.ReadDir(fdDir)
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, fd := range fds {
		n, _ := strconv.Atoi(fd.Name())
		target, err := os.Readlink(filepath.Join(fdDir, fd.Name()))
		if err != nil {
			continue
		}
		if strings.HasPrefix(target, "socket:") {
			t.Errorf("descriptor %d is a socket (%s)", n, target)
		}
		if n <= 2 {
			continue
		}
		if target == "anon_inode:[eventpoll]" || target == "anon_inode:[eventfd]" {
			continue
		}
		if strings.HasPrefix(target, "anon_inode:") {
			t.Errorf("descriptor %d is an unexpected anonymous inode %s", n, target)
			continue
		}
		info, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/fdinfo/" + fd.Name())
		if err != nil {
			continue
		}
		flags := ""
		for _, line := range strings.Split(string(info), "\n") {
			if v, ok := strings.CutPrefix(line, "flags:"); ok {
				flags = strings.TrimSpace(v)
			}
		}
		f, err := strconv.ParseInt(flags, 8, 64)
		if err != nil || f&3 != 0 {
			t.Errorf("descriptor %d (%s) is not read-only: flags %q", n, target, flags)
		}
		t.Logf("descriptor %d -> %s flags %s", n, target, flags)
	}

	// Children, over the whole process table.
	procs, _ := os.ReadDir("/proc")
	for _, p := range procs {
		if _, err := strconv.Atoi(p.Name()); err != nil {
			continue
		}
		f := statusFields(t, "/proc/"+p.Name()+"/status")
		if f != nil && f["PPid"] == strconv.Itoa(pid) {
			t.Errorf("process %s is a child of the server", p.Name())
		}
	}

	_ = in.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("server exit: %v; stderr %q", err, se.String())
		}
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("server did not exit")
	}
	if se.Len() != 0 {
		t.Errorf("stderr %q, want empty", se.String())
	}
}

var (
	confineHelperOnce sync.Once
	confineHelperBin  string
	confineHelperErr  error
)

// confineHelper builds internal/confine's test helper (never race-built).
func confineHelper(t *testing.T) string {
	t.Helper()
	confineHelperOnce.Do(func() {
		dir, err := os.MkdirTemp("", "cdx-confine-helper-")
		if err != nil {
			confineHelperErr = err
			return
		}
		confineHelperBin = filepath.Join(dir, "confinehelper")
		cmd := exec.Command("go", "build", "-o", confineHelperBin, "github.com/spinnaker-wind/canton-dx/internal/confine/internal/confinehelper")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOFLAGS=-mod=readonly", "GOPROXY=off", "GOTOOLCHAIN=local", "GOWORK=off")
		if out, err := cmd.CombinedOutput(); err != nil {
			confineHelperErr = errors.New("go build helper: " + err.Error() + "\n" + string(out))
		}
	})
	if confineHelperErr != nil {
		t.Fatal(confineHelperErr)
	}
	if err := exec.Command(confineHelperBin, "plain", "probe").Run(); err != nil {
		t.Skip("SKIPPED: this environment does not let a process install a seccomp filter: " + err.Error())
	}
	return confineHelperBin
}

// TestMcpProcessHardStart is proof (f): under an outer filter that answers
// EPERM to seccomp(2) and prctl(2), "cdx mcp" cannot confine itself and
// refuses to start: exit 2, exactly the line V7 on stderr, nothing on stdout.
func TestMcpProcessHardStart(t *testing.T) {
	h := confineHelper(t)
	markInheritedCloexec()
	cmd := exec.Command(h, "plain", "eperm-exec", procBinary(t), "mcp", "--workspace", t.TempDir())
	cmd.Env = []string{}
	cmd.Stdin = strings.NewReader(procInit + "\n")
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err := cmd.Run()
	code := -1
	if cmd.ProcessState != nil {
		ws := cmd.ProcessState.Sys().(syscall.WaitStatus)
		if ws.Signaled() {
			t.Fatalf("killed by %v; stdout %q stderr %q", ws.Signal(), so.String(), se.String())
		}
		code = ws.ExitStatus()
	} else if err != nil {
		t.Fatal(err)
	}
	if code != 2 || se.String() != "cdx mcp: confinement failed; refusing to start\n" || so.Len() != 0 {
		t.Errorf("exit %d, stderr %q, stdout %q; want exit 2, exactly V7, empty stdout", code, se.String(), so.String())
	}
}

// TestMcpProcessHardStartTwin: the same helper start WITHOUT the outer
// filter serves normally, so the refusal above comes from the failed install.
func TestMcpProcessHardStartTwin(t *testing.T) {
	r := procRun(t, nil, []string{"--workspace", t.TempDir()}, procInit)
	if r.code != 0 || r.stderr != "" || len(r.answers) != 1 {
		t.Errorf("exit %d stderr %q answers %q", r.code, r.stderr, r.answers)
	}
}

// syncBuffer is a bytes.Buffer that can be written by the copier goroutine of
// os/exec and read by the test at the same time.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func (s *syncBuffer) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Len()
}

// TestMcpMultiCallCgoNoSIGSYS is the regression test for the Linux/amd64
// SIGSYS kill during multi-call "cdx mcp" sessions on default (cgo-enabled)
// builds.
//
// When "./cmd/cdx" is built without CGO_ENABLED=0 on Linux (the default of
// "go build ./cmd/cdx" when a C compiler is present), the binary links
// runtime/cgo and glibc (via net). Whenever the Go scheduler spawns a new OS
// thread after confine.Apply() has installed the seccomp filter, glibc's
// pthread_create probes clone3 (which returns ENOSYS), falls back to clone(2)
// with flags 0x3d0f00 (adding CLONE_PARENT_SETTID and CLONE_CHILD_CLEARTID to
// the pure-Go thread flags 0xd0f00), and the new thread calls set_robust_list
// and rseq during start_thread. Before the fix, clone(0x3d0f00) was killed
// immediately by SECCOMP_RET_KILL_PROCESS (SIGSYS, signal 31).
//
// This test builds a cgo-enabled binary, runs five interactive multi-call
// sessions with GOMAXPROCS=8 across all five read-only MCP tools, and verifies
// that every session completes with exit code 0, empty stderr, every expected
// JSON-RPC answer, active seccomp confinement on every thread, and
// non-dumpable / RLIMIT_CORE=0 settings intact.
func TestMcpMultiCallCgoNoSIGSYS(t *testing.T) {
	if _, err := exec.LookPath("gcc"); err != nil {
		if _, err2 := exec.LookPath("cc"); err2 != nil {
			t.Skip("SKIPPED: no C compiler (gcc/cc) in PATH to build cgo-enabled cdx binary")
		}
	}
	_ = confineHelper(t)
	markInheritedCloexec()

	// Build a cgo-enabled cdx binary in a temporary directory, explicitly
	// overriding any inherited CGO_ENABLED=0 from the parent test runner.
	binDir := t.TempDir()
	cgoBin := filepath.Join(binDir, "cdx-cgo")
	buildCmd := exec.Command("go", "build", "-o", cgoBin, ".")
	var buildEnv []string
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); k == "CGO_ENABLED" {
			continue
		}
		buildEnv = append(buildEnv, kv)
	}
	buildCmd.Env = append(buildEnv, "CGO_ENABLED=1", "GOFLAGS=-mod=readonly", "GOPROXY=off", "GOTOOLCHAIN=local", "GOWORK=off")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("CGO_ENABLED=1 go build ./cmd/cdx: %v\n%s", err, out)
	}

	// Prepare a workspace with a small valid scenario file so all five tools
	// (including workspace-reading tools) are exercised.
	ws := t.TempDir()
	scenario := "version: 1\nname: sigsys-regression\nparties: [Alice]\nsteps:\n  - name: create\n    actAs: [Alice]\n    create:\n      template: Main:Asset\n      args: {}\n"
	if err := os.WriteFile(filepath.Join(ws, "scenario.yaml"), []byte(scenario), 0o600); err != nil {
		t.Fatal(err)
	}

	base := statusFields(t, "/proc/self/status")
	baseFilters, haveBase := 0, false
	if base != nil {
		if v, ok := base["Seccomp_filters"]; ok {
			if n, err := strconv.Atoi(v); err == nil {
				baseFilters, haveBase = n, true
			}
		}
	}
	wantFilters := strconv.Itoa(baseFilters + 1)

	// Build a multi-call interactive session of 30 tool calls cycling through
	// all five MCP tools.
	session := []string{
		procInit,
		procInited,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
	}
	for i := 3; i < 33; i++ {
		id := strconv.Itoa(i)
		switch i % 5 {
		case 0:
			session = append(session, procCall(id, "cdx_explain_error", `{"code":"CONTRACT_NOT_FOUND"}`, ""))
		case 1:
			session = append(session, procCall(id, "cdx_get_schema", `{"name":"scenario"}`, ""))
		case 2:
			session = append(session, procCall(id, "cdx_scaffold_plan", `{"template":"basic"}`, ""))
		case 3:
			session = append(session, procCall(id, "cdx_validate_scenario", `{"path":"scenario.yaml"}`, ""))
		case 4:
			session = append(session, procCall(id, "cdx_inspect_step", `{"path":"scenario.yaml","step":0}`, ""))
		}
	}
	wantAnswers := len(session) - 1 // every message except notifications/initialized

	const sessions = 5
	for run := 0; run < sessions; run++ {
		cmd := exec.Command(cgoBin, "mcp", "--workspace", ws)
		cmd.Env = []string{"GOMAXPROCS=8"}
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		var se bytes.Buffer
		cmd.Stderr = &se
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		pid := cmd.Process.Pid

		lines := make(chan string, wantAnswers+4)
		go func() {
			r := bufio.NewReader(out)
			for {
				line, err := r.ReadString('\n')
				if len(line) > 0 {
					lines <- line
				}
				if err != nil {
					close(lines)
					return
				}
			}
		}()

		answers := 0
		for _, m := range session {
			if _, err := in.Write([]byte(m + "\n")); err != nil {
				break
			}
			if !strings.Contains(m, `"id":`) {
				continue
			}
			select {
			case _, ok := <-lines:
				if !ok {
					goto waitExit
				}
				answers++
			case <-time.After(10 * time.Second):
				_ = cmd.Process.Kill()
				t.Fatalf("session %d: timed out waiting for answer %d", run, answers+1)
			}
		}

		// On the final session, verify confinement and non-dumpable state on
		// the live multi-threaded cgo server before closing standard input.
		if run == sessions-1 {
			tasks, err := os.ReadDir("/proc/" + strconv.Itoa(pid) + "/task")
			if err != nil {
				t.Errorf("session %d: read /proc/%d/task: %v", run, pid, err)
			} else {
				for _, task := range tasks {
					f := statusFields(t, "/proc/"+strconv.Itoa(pid)+"/task/"+task.Name()+"/status")
					if f == nil {
						continue
					}
					if f["Seccomp"] != "2" || f["NoNewPrivs"] != "1" {
						t.Errorf("session %d thread %s: Seccomp %q NoNewPrivs %q, want 2 and 1", run, task.Name(), f["Seccomp"], f["NoNewPrivs"])
					}
					if v, ok := f["Seccomp_filters"]; ok && haveBase && v != wantFilters {
						t.Errorf("session %d thread %s: Seccomp_filters %q, want %s (baseline %d + 1)", run, task.Name(), v, wantFilters, baseFilters)
					}
				}
			}
			_ = requireServerNonDumpable(t, pid)
		}

	waitExit:
		_ = in.Close()
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done:
			if err != nil {
				var sig string
				if cmd.ProcessState != nil {
					if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
						sig = fmt.Sprintf(" (signal %d: %v)", ws.Signal(), ws.Signal())
					}
				}
				t.Fatalf("session %d: server exited with error %v%s after %d/%d answers; stderr %q", run, err, sig, answers, wantAnswers, se.String())
			}
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
			t.Fatalf("session %d: server did not exit within 10 s", run)
		}
		if answers != wantAnswers {
			t.Fatalf("session %d: got %d answers, want %d; stderr %q", run, answers, wantAnswers, se.String())
		}
		if se.Len() != 0 {
			t.Fatalf("session %d: stderr %q, want empty", run, se.String())
		}
	}
}
