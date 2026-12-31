//go:build linux

// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// Canary, descriptor and socket suites of M4 slice S7 (criterion M4-X7 (d)
// and (e)), on the real "cdx mcp" binary.
//
// Canaries are a REGRESSION DETECTOR, not a proof: they detect a server
// that starts a program. The kernel filter of slice S10 is the proof. The
// docs say "tests detect, they do not prove".
//
//   - PATH canaries: a directory with executable scripts named dpm, java,
//     sh, bash, git, curl and bwrap is put first in the child's PATH. Each
//     script writes a marker file. After the sweep no marker may exist.
//   - Absolute-path canaries: where an unprivileged user and mount
//     namespace can be created (unshare -rm), the sweep runs inside it
//     with a canary script bind-mounted over /bin/sh, /usr/bin/env and
//     /usr/bin/git, which catches a program started by absolute path.
//     Where the namespace cannot be created the check prints SKIPPED.
//   - No socket descriptor: while the sweep runs, every entry of
//     /proc/<pid>/fd is read with readlink at several points, and none may
//     be a socket:[inode]. /proc/<pid>/net is not used: it lists the whole
//     network namespace.
//
// Every check has a planted twin: a canary script that is run must leave
// its marker, and a child that holds a socket must be reported.

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// secCanaryNames are the program names of the PATH canaries.
var secCanaryNames = []string{"dpm", "java", "sh", "bash", "git", "curl", "bwrap"}

// secCanaryScript is the body of a canary: it records that it ran.
func secCanaryScript(marker string) string {
	return "#!/bin/sh\n: > " + marker + "\nexit 0\n"
}

// secCanaryDir writes the PATH canaries into a new directory and returns
// the directory and the marker directory.
func secCanaryDir(t *testing.T) (bin, markers string) {
	t.Helper()
	bin, markers = t.TempDir(), t.TempDir()
	for _, n := range secCanaryNames {
		p := filepath.Join(bin, n)
		if err := os.WriteFile(p, []byte(secCanaryScript(filepath.Join(markers, n))), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return bin, markers
}

// secMarkers returns the names of the marker files in dir.
func secMarkers(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

// secSweepMessages is the message list of the sweep: handshake, tools/list
// and every corpus row, each with its own id.
func secSweepMessages() []string {
	msgs := []string{procInit, procInited, "{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\"}"}
	id := 3
	for _, row := range secRows() {
		msgs = append(msgs, strings.Replace(row.msg, "\"id\":\"2\"", "\"id\":\""+itoaJSON(id)+"\"", 1))
		id++
	}
	return msgs
}

// TestSecPathCanaries: no PATH canary ran during the sweep.
func TestSecPathCanaries(t *testing.T) {
	skipUnlessMcpSessionSupported(t)
	ws := secCorpusWorkspace(t)
	bin, markers := secCanaryDir(t)
	r := secPlay(t, secSpec{ws: ws, env: []string{"PATH=" + bin + ":/usr/bin:/bin"}}, secSweepMessages()...)
	if r.code != 0 || r.stderr != "" {
		t.Errorf("sweep: exit %d stderr %q", r.code, r.stderr)
	}
	if len(r.lines) != len(secSweepMessages())-1 {
		t.Errorf("%d answers", len(r.lines))
	}
	if m := secMarkers(t, markers); len(m) != 0 {
		t.Errorf("canaries ran: %q", m)
	}
}

// TestSecPathCanaryTwin: the canary scripts really write their marker when
// they are run, so "no marker" means "not run".
func TestSecPathCanaryTwin(t *testing.T) {
	bin, markers := secCanaryDir(t)
	for _, n := range secCanaryNames {
		if err := exec.Command(filepath.Join(bin, n)).Run(); err != nil {
			t.Fatalf("running canary %s: %v", n, err)
		}
	}
	if m := secMarkers(t, markers); len(m) != len(secCanaryNames) {
		t.Errorf("markers %q, want one per canary", m)
	}
}

// secBuildCanaryBinary builds a tiny static program that creates the file
// named by its first argument, or the file named by the environment
// variable CDX_CANARY_MARKER when it gets no argument. It is a binary and
// not a shell script on purpose: a script starts with "#!/bin/sh", and
// /bin/sh is one of the paths the canary is bind-mounted over, which would
// make the script call itself.
func secBuildCanaryBinary(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src := "package main\n\nimport \"os\"\n\nfunc main() {\n\tp := os.Getenv(\"CDX_CANARY_MARKER\")\n\tif len(os.Args) > 1 {\n\t\tp = os.Args[1]\n\t}\n\t_ = os.WriteFile(p, nil, 0o600)\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module canary\n\ngo 1.21\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "canary")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOFLAGS=-mod=mod", "GOPROXY=off", "GOTOOLCHAIN=local", "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the canary: %v\n%s", err, out)
	}
	return bin
}

// secNamespaceState says whether the bind-mount canary check can run here.
// It returns "" when it can, and the reason otherwise.
func secNamespaceState() string {
	if _, err := exec.LookPath("unshare"); err != nil {
		return "unshare is not installed"
	}
	if _, err := exec.LookPath("mount"); err != nil {
		return "mount is not installed"
	}
	if out, err := exec.Command("unshare", "-rm", "true").CombinedOutput(); err != nil {
		return "unshare -rm does not work: " + strings.TrimSpace(string(out))
	}
	return ""
}

// TestSecBindMountCanaries runs the sweep inside a user and mount namespace
// with a canary bind-mounted over /bin/sh, /usr/bin/env and /usr/bin/git.
func TestSecBindMountCanaries(t *testing.T) {
	if why := secNamespaceState(); why != "" {
		secSkipUnlessCINamespace(t, why) // fails on CI, except the counted userns skip (S7 LOW-1)
	}
	secRanOnCI(t, "bind-mount canary sweep inside unshare -rm")
	ws := secCorpusWorkspace(t)
	markers := t.TempDir()
	canary := secBuildCanaryBinary(t)
	// The wrapper creates the namespace, bind-mounts the canary over the
	// three absolute paths, and then replaces itself with the server. The
	// marker directory and the canary are given as arguments of sh.
	script := "mount --bind \"$1\" /bin/sh && mount --bind \"$1\" /usr/bin/env && mount --bind \"$1\" /usr/bin/git && shift && exec \"$@\""
	wrapper := []string{"unshare", "-rm", "/bin/sh", "-c", script, "sh", canary}
	r := secPlay(t, secSpec{ws: ws, wrapper: wrapper, env: []string{"CDX_CANARY_MARKER=" + filepath.Join(markers, "absolute")}}, secSweepMessages()...)
	if r.code != 0 || r.stderr != "" {
		t.Errorf("sweep in the namespace: exit %d stderr %q", r.code, r.stderr)
	}
	if len(r.lines) != len(secSweepMessages())-1 {
		t.Errorf("%d answers", len(r.lines))
	}
	if m := secMarkers(t, markers); len(m) != 0 {
		t.Errorf("an absolute-path canary ran: %q", m)
	}
}

// TestSecBindMountCanaryTwin: inside the same namespace, running /bin/sh
// leaves the marker, so the check above can fail.
func TestSecBindMountCanaryTwin(t *testing.T) {
	if why := secNamespaceState(); why != "" {
		secSkipUnlessCINamespace(t, why) // fails on CI, except the counted userns skip (S7 LOW-1)
	}
	secRanOnCI(t, "bind-mount canary twin inside unshare -rm")
	markers := t.TempDir()
	canary := secBuildCanaryBinary(t)
	script := "mount --bind \"$1\" /bin/sh && mount --bind \"$1\" /usr/bin/env && mount --bind \"$1\" /usr/bin/git && /bin/sh; /usr/bin/env; /usr/bin/git; exit 0"
	cmd := exec.Command("unshare", "-rm", "/bin/sh", "-c", script, "sh", canary)
	cmd.Env = []string{"CDX_CANARY_MARKER=" + filepath.Join(markers, "absolute")}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("namespace twin: %v %s", err, out)
	}
	if m := secMarkers(t, markers); len(m) == 0 {
		t.Error("running the bind-mounted canary left no marker")
	}
}

// secSocketFDs returns the descriptors of pid that are sockets, and the
// number of descriptors read. ok is false when /proc/<pid>/fd cannot be
// read (the process ended).
func secSocketFDs(pid int) (sockets []string, count int, ok bool) {
	dir := "/proc/" + strconv.Itoa(pid) + "/fd"
	es, err := os.ReadDir(dir)
	if err != nil {
		return nil, 0, false
	}
	for _, e := range es {
		target, err := os.Readlink(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		count++
		if strings.HasPrefix(target, "socket:") {
			sockets = append(sockets, e.Name()+" -> "+target)
		}
	}
	return sockets, count, true
}

// TestSecNoSocketFD samples the descriptors of the live server at several
// points of the sweep and requires that none is a socket.
func TestSecNoSocketFD(t *testing.T) {
	skipUnlessMcpSessionSupported(t)
	ws := secCorpusWorkspace(t)
	p := secStart(t, secSpec{ws: ws})
	samples, seen := 0, 0
	check := func() {
		socks, n, ok := secSocketFDs(p.pid())
		if !ok {
			return
		}
		samples++
		seen += n
		for _, s := range socks {
			t.Errorf("the server holds a socket descriptor: %s", s)
		}
	}
	for _, m := range secSweepMessages() {
		p.send(m)
		if strings.Contains(m, "\"id\":") {
			if _, ok := p.answer(); !ok {
				t.Fatalf("the server ended during the sweep; stderr %q", p.se.String())
			}
		}
		check()
	}
	check()
	// Since M6 slice S3 the server is not dumpable, and a test without
	// ptrace read access to it cannot read the descriptor targets of a
	// non-dumpable process. Then the check requires instead that the server
	// really is non-dumpable (which is why the scan is impossible) and that
	// an inherited socket makes the real "cdx mcp" refuse to start. A socket
	// created later is killed by the filter (TestKernelDeniedProcess in
	// internal/confine). See nondumpable_linux_test.go. The same non-dumpable fallback applies on linux/arm64, which installs the same filter.
	//
	// The scan is impossible in two cases:
	//   - the test is not root: /proc/<pid>/fd cannot be listed, so no
	//     sample is taken (samples == 0);
	//   - the test is root without CAP_SYS_PTRACE (for example root in the
	//     quickstart-verify container, whose Docker default capability set
	//     has no CAP_SYS_PTRACE): /proc/<pid>/fd can be listed, but every
	//     readlink is refused, so samples are taken and no descriptor is
	//     read (samples > 0, seen == 0).
	// Root with CAP_SYS_PTRACE reads the descriptors, and the scan runs and
	// is required, as before.
	if (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64") && os.Geteuid() != 0 {
		if samples != 0 {
			t.Errorf("%d descriptor samples were read; a non-dumpable server hides /proc/<pid>/fd from the same user", samples)
		}
		requireServerNonDumpable(t, p.pid())
		requireInheritedSocketRefused(t)
	}
	rootNoScan := (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64") && os.Geteuid() == 0 && seen == 0
	if rootNoScan {
		requireRootCannotReadServerFDs(t, p.pid(), samples)
		requireServerNonDumpable(t, p.pid())
		requireInheritedSocketRefused(t)
	}
	r := p.finish()
	if r.code != 0 || r.stderr != "" {
		t.Errorf("exit %d stderr %q", r.code, r.stderr)
	}
	if ((runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") || (os.Geteuid() == 0 && !rootNoScan)) && (samples < 5 || seen == 0) {
		t.Errorf("only %d samples and %d descriptors read", samples, seen)
	}
	t.Logf("samples %d, descriptors read %d", samples, seen)
}

// requireRootCannotReadServerFDs is the root-without-CAP_SYS_PTRACE branch
// of TestSecNoSocketFD. It runs while the server is still alive and
// requires, without skipping anything:
//   - samples were taken (the directory could be listed) and CAP_SYS_PTRACE
//     is not effective, so the missing descriptors are explained;
//   - every readlink of /proc/<pid>/fd of the server fails with permission
//     denied, the visible effect of PR_SET_DUMPABLE 0 on a root reader
//     without CAP_SYS_PTRACE;
//   - positive control: the descriptor targets of a dumpable child (/bin/sleep)
//     started the same way are readable by this process, so the refusal
//     above is not an ambient /proc restriction.
//
// If descriptors were not read because the scan itself is broken while this
// root does have CAP_SYS_PTRACE, the capability check fails. If the server
// were dumpable, its descriptor targets would be readable and the
// permission check fails.
func requireRootCannotReadServerFDs(t *testing.T, pid, samples int) {
	t.Helper()
	if samples == 0 {
		t.Errorf("root: /proc/%d/fd of the server could not be listed at all", pid)
	}
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "CapEff:"); ok {
			n, err := strconv.ParseUint(strings.TrimSpace(v), 16, 64)
			if err != nil {
				t.Fatal(err)
			}
			if n&(1<<unix.CAP_SYS_PTRACE) != 0 {
				t.Errorf("root with CAP_SYS_PTRACE read no descriptor of the server; the scan is required here")
			}
		}
	}
	dir := "/proc/" + strconv.Itoa(pid) + "/fd"
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Errorf("root: list %s: %v", dir, err)
	} else if len(es) == 0 {
		t.Errorf("root: %s is empty", dir)
	}
	for _, e := range es {
		if _, err := os.Readlink(filepath.Join(dir, e.Name())); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("root: readlink %s/%s: %v, want permission denied (server not dumpable)", dir, e.Name(), err)
		}
	}
	ctl := exec.Command("/bin/sleep", "10")
	if err := ctl.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ctl.Process.Kill(); _ = ctl.Wait() }()
	// Start returns as soon as the kernel has completed execve, but
	// /bin/sleep is dynamically linked and its libc startup still opens and
	// closes files (for example locale data) on descriptor 3. If
	// /proc/<pid>/fd is listed while such a short-lived descriptor is open
	// and the readlink runs after it was closed, the readlink fails with
	// ENOENT although the child is dumpable and /proc is not restricted
	// (seen in quickstart-verify on main a6770f2a: "readlink
	// /proc/<pid>/fd/3 of a dumpable child: no such file or directory").
	// So wait until the child is sleeping (state S), which sleep reaches
	// only after its startup, and its descriptor table is stable. Nothing
	// is skipped: if the child never reaches S, the control fails.
	if !waitSleeping(ctl.Process.Pid, 5*time.Second) {
		t.Errorf("positive control: dumpable child %d did not reach the sleeping state", ctl.Process.Pid)
		return
	}
	cdir := "/proc/" + strconv.Itoa(ctl.Process.Pid) + "/fd"
	ces, err := os.ReadDir(cdir)
	if err != nil || len(ces) == 0 {
		t.Errorf("positive control: list %s: %v (%d entries)", cdir, err, len(ces))
		return
	}
	for _, e := range ces {
		if _, err := os.Readlink(filepath.Join(cdir, e.Name())); err != nil {
			t.Errorf("positive control: readlink %s/%s of a dumpable child: %v; /proc is restricted for this root, so the server check cannot show non-dumpability", cdir, e.Name(), err)
		}
	}
}

// waitSleeping reports whether pid reaches the sleeping state (S in the
// third field of /proc/<pid>/stat) within timeout. It returns false when
// the timeout passes or the process ends.
func waitSleeping(pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			return false
		}
		// The command name in parentheses may itself contain spaces or
		// parentheses, so the state is the field after the last ')'.
		if i := strings.LastIndex(string(b), ")"); i >= 0 && len(b) > i+2 {
			switch b[i+2] {
			case 'S':
				return true
			case 'Z', 'X':
				return false
			}
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(time.Millisecond)
	}
}

// TestSecSocketFDTwin: a child process that holds a socket is reported by
// the same reader, and a child that holds none is not.
func TestSecSocketFDTwin(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	f, err := ln.(*net.TCPListener).File()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	// A child that inherits the listening socket as descriptor 3.
	withSock := exec.Command("/bin/sleep", "10")
	withSock.ExtraFiles = []*os.File{f}
	if err := withSock.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = withSock.Process.Kill(); _ = withSock.Wait() }()
	plain := exec.Command("/bin/sleep", "10")
	if err := plain.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = plain.Process.Kill(); _ = plain.Wait() }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		socks, _, ok := secSocketFDs(withSock.Process.Pid)
		if ok && len(socks) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the socket of the twin child was not seen")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if socks, _, ok := secSocketFDs(plain.Process.Pid); !ok || len(socks) != 0 {
		t.Errorf("a child without sockets was reported: %q", socks)
	}
}

// secDescendants returns the child processes of pid, from
// /proc/<pid>/task/<pid>/children.
func secDescendants(pid int) []int {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/task/" + strconv.Itoa(pid) + "/children")
	if err != nil {
		return nil
	}
	var out []int
	for _, f := range strings.Fields(string(b)) {
		if n, err := strconv.Atoi(f); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// secServerPID returns the process id of the server started as p: p itself,
// or, when p is a wrapper that did not replace itself, its only child.
func secServerPID(p *secProc) int {
	if kids := secDescendants(p.pid()); len(kids) == 1 {
		return kids[0]
	}
	return p.pid()
}

// TestSecNoSocketFDNetNamespace repeats the descriptor check inside a user
// and network namespace (unshare -rn), which has no network at all, so a
// socket opened by the server could only be a local one. Where the
// namespace cannot be created the check prints SKIPPED.
func TestSecNoSocketFDNetNamespace(t *testing.T) {
	if _, err := exec.LookPath("unshare"); err != nil {
		secSkipUnlessCI(t, "unshare is not installed") // fails on CI (independent security review S7 LOW-1)
	}
	if out, err := exec.Command("unshare", "-rn", "true").CombinedOutput(); err != nil {
		secSkipUnlessCINamespace(t, "unshare -rn does not work: "+strings.TrimSpace(string(out))) // fails on CI, except the counted userns skip (S7 LOW-1)
	}
	secRanOnCI(t, "socket-fd check inside unshare -rn")
	ws := secCorpusWorkspace(t)
	p := secStart(t, secSpec{ws: ws, wrapper: []string{"unshare", "-rn"}})
	samples, seen := 0, 0
	for _, m := range secSweepMessages() {
		p.send(m)
		if strings.Contains(m, "\"id\":") {
			if _, ok := p.answer(); !ok {
				t.Fatalf("the server ended during the sweep; stderr %q", p.se.String())
			}
		}
		socks, n, ok := secSocketFDs(secServerPID(p))
		if !ok {
			continue
		}
		samples++
		seen += n
		for _, s := range socks {
			t.Errorf("the server holds a socket descriptor: %s", s)
		}
	}
	r := p.finish()
	if r.code != 0 || r.stderr != "" {
		t.Errorf("exit %d stderr %q", r.code, r.stderr)
	}
	if samples < 5 || seen == 0 {
		t.Errorf("only %d samples and %d descriptors read", samples, seen)
	}
	t.Logf("samples %d, descriptors read %d", samples, seen)
}
