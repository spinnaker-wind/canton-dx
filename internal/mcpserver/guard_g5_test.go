// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpserver

// Guard G5 of M4 (plan section 4.6, criterion M4-X7 (c)): the probe-binary
// symbol check, added in slice S7.
//
// The test builds the throwaway program testdata/probe, which links the whole
// M4 library closure (the entry points that cmd/cdx/mcpcmd.go calls), and
// reads its symbol table with "go tool nm". No linked symbol may be a
// function of os/exec, os.StartProcess, syscall.Exec, syscall.ForkExec, a
// net.Listen function, or a method of net/http.(*Server) or
// net/http.(*Client). The linker drops functions that nothing reaches, so a
// linked banned symbol means that some reachable M4 code can start a
// program or listen.
//
// The shipped cdx binary links os/exec for "cdx test", so the scan is done
// on the probe and not on cdx. The check runs on linux/amd64, as the plan
// says; elsewhere it prints SKIPPED. It uses only "go build" and
// "go tool nm", no new dependency.
//
// Failing twins: probe variants that call exec.Command, net.Listen,
// syscall.Exec, or http.ListenAndServe and http.Get are generated in a
// temporary directory inside testdata/probe (removed afterwards), built and
// scanned, and each must be reported.

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// g5Banned reports whether the symbol name sym is one of the banned symbols.
func g5Banned(sym string) bool {
	switch {
	case strings.HasPrefix(sym, "os/exec."),
		sym == "os.StartProcess",
		sym == "syscall.Exec",
		sym == "syscall.ForkExec",
		sym == "syscall.forkExec",
		strings.HasPrefix(sym, "net.Listen"),
		strings.HasPrefix(sym, "net/http.(*Server)."),
		strings.HasPrefix(sym, "net/http.(*Client)."):
		return true
	}
	return false
}

// g5Scan returns the banned symbols in the "go tool nm" output nm.
func g5Scan(nm string) []string {
	var bad []string
	for _, l := range strings.Split(nm, "\n") {
		f := strings.Fields(l)
		if len(f) < 3 {
			continue
		}
		if g5Banned(f[len(f)-1]) {
			bad = append(bad, f[len(f)-1])
		}
	}
	return bad
}

// g5Env is the environment of the go commands: no downloads, no toolchain
// switch.
func g5Env() []string {
	return append(os.Environ(), "CGO_ENABLED=0", "GOFLAGS=-mod=readonly", "GOPROXY=off", "GOTOOLCHAIN=local", "GOWORK=off")
}

// g5Build builds the package pkg (relative to the repository root) into a
// temporary binary and returns its "go tool nm" output.
func g5Build(t *testing.T, pkg string) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "probe")
	cmd := exec.Command("go", "build", "-o", bin, pkg)
	cmd.Dir = root
	cmd.Env = g5Env()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build %s: %v\n%s", pkg, err, out)
	}
	nm := exec.Command("go", "tool", "nm", bin)
	nm.Dir = root
	nm.Env = g5Env()
	out, err := nm.CombinedOutput()
	if err != nil {
		t.Fatalf("go tool nm: %v\n%s", err, out)
	}
	return string(out)
}

// g5LinuxAmd64 skips with SKIPPED outside linux/amd64.
func g5LinuxAmd64(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("SKIPPED: guard G5 runs on linux/amd64 only")
	}
}

// TestG5ProbeSymbols is the guard.
func TestG5ProbeSymbols(t *testing.T) {
	g5LinuxAmd64(t)
	nm := g5Build(t, "./internal/mcpserver/testdata/probe")
	// The probe must really link the M4 code, or an empty scan proves
	// nothing: look for the server entry point and a tool handler.
	for _, want := range []string{"internal/mcpserver.Run", "internal/mcpserver.runSchema", "internal/mcptools."} {
		if !strings.Contains(nm, want) {
			t.Errorf("the probe does not link %s", want)
		}
	}
	if n := len(strings.Split(nm, "\n")); n < 1000 {
		t.Errorf("only %d symbols in the probe", n)
	}
	for _, s := range g5Scan(nm) {
		t.Errorf("banned symbol linked into the probe: %s", s)
	}
}

// g5TwinSource returns the probe source with extra imports and a statement
// that is compiled but runs only for an impossible argument.
func g5TwinSource(t *testing.T, imports, stmt string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "probe", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	src = strings.Replace(src, "\n\t\"os\"\n", "\n\t\"os\"\n"+imports, 1)
	src = strings.Replace(src, "func main() {\n", "func main() {\n\tif len(os.Args) > 100 {\n\t\t"+stmt+"\n\t}\n", 1)
	return src
}

// TestG5Twins plants each banned capability into a probe variant.
func TestG5Twins(t *testing.T) {
	g5LinuxAmd64(t)
	twins := map[string][2]string{
		"exec.Command":        {"\t\"os/exec\"\n", "_ = exec.Command(\"true\")"},
		"net.Listen":          {"\t\"net\"\n", "_, _ = net.Listen(\"tcp\", \"127.0.0.1:0\")"},
		"syscall.Exec":        {"\t\"syscall\"\n", "_ = syscall.Exec(\"/bin/true\", nil, nil)"},
		"http server, client": {"\t\"net/http\"\n", "_ = http.ListenAndServe(\":0\", nil); _, _ = http.Get(\"http://x\")"},
	}
	for name, tw := range twins {
		t.Run(name, func(t *testing.T) {
			// The variant lives inside the module, below testdata/probe, so
			// that it can import the internal packages. testdata is ignored
			// by "go build ./...". The directory is removed at the end.
			dir, err := os.MkdirTemp(filepath.Join("testdata", "probe"), "twin")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
			if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(g5TwinSource(t, tw[0], tw[1])), 0o600); err != nil {
				t.Fatal(err)
			}
			nm := g5Build(t, "./"+filepath.ToSlash(filepath.Join("internal", "mcpserver", dir)))
			if got := g5Scan(nm); len(got) == 0 {
				t.Errorf("planted %s was not reported", name)
			}
		})
	}
}

// TestG5ScanTwin checks the scanner itself on planted symbol tables.
func TestG5ScanTwin(t *testing.T) {
	clean := "  1000 T main.main\n  1001 T net.socket\n  1002 T syscall.Listen\n  1003 T github.com/modelcontextprotocol/go-sdk/mcp.(*Server).subscriptionsListen\n"
	if got := g5Scan(clean); len(got) != 0 {
		t.Errorf("clean table reported: %q", got)
	}
	for _, sym := range []string{"os/exec.Command", "os.StartProcess", "syscall.Exec", "syscall.ForkExec", "net.Listen", "net.ListenConfig.Listen", "net/http.(*Server).Serve", "net/http.(*Client).Do"} {
		if got := g5Scan("  2000 T " + sym + "\n"); len(got) != 1 {
			t.Errorf("%s was not reported", sym)
		}
	}
}
