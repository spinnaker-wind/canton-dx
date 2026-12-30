// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package sandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// The test binary doubles as a fake `dpm`: when CDX_FAKE_DPM_MODE is
// set (through Config.Env, the only way past buildEnv), TestMain runs
// fakeDPM instead of the tests. It mimics `dpm sandbox`: it parses the
// six port flags and --canton-port-file, prints the JVM's "Picked up
// JAVA_TOOL_OPTIONS" line, binds the ports, opens one loopback
// connection and one loopback UDP socket, then writes the port file atomically (ledger, admin and
// json only, as in the S4 evidence run). Modes:
//
//	ok           ready after CDX_FAKE_DPM_DELAY_MS (default 50)
//	never-ready  binds but never writes the port file
//	exit-early   prints a usage error and exits 2
//	wrong-port   reports ledgerApi+1000
//	exit-ready   writes the port file, then exits 3 at once
//	bind-any     binds the json port on 0.0.0.0
//	udp-any      also binds a UDP socket on 0.0.0.0 (every mode binds one on 127.0.0.1)
//	addr-in-use  prints "address already in use" and exits 3 before the port file
//	no-j4s       omits the "Picked up" line
//	fifo-portfile     makes the port file a FIFO
//	symlink-portfile  makes the port file a symlink to a valid file
//	ignore-int   ignores SIGINT and SIGTERM (needs SIGKILL)
//	grandchild   forks a same-group child that ignores SIGINT/SIGTERM
//	fork-then-exit  setsid child's helper: fork grandchild-proc and exit
//	                so tests can sweep leftovers after the leader is reaped
//	regrp-stay   waits for one byte on stdin, then setsid (new pgrp/sid)
//	             and stays alive so a later test can check owner liveness
//	env-names    also prints the sorted names (never values) of its env
//	auth-inspect logs -c flag, sorted env names, and SHA-256 of any generated auth var
//	auth-echo-fail echoes any generated auth var to stderr and exits 2 before ready
func TestMain(m *testing.M) {
	if mode := os.Getenv("CDX_FAKE_DPM_MODE"); mode != "" {
		os.Exit(fakeDPM(mode, os.Args[1:]))
	}
	os.Exit(m.Run())
}

var (
	keptMu sync.Mutex
	kept   []net.Conn
)

func keep(c net.Conn) { keptMu.Lock(); kept = append(kept, c); keptMu.Unlock() }

func fakeDPM(mode string, args []string) int {
	// Watchdog: a fake never outlives the test binary that started it
	// (or, for grandchild-proc, the fake leader).
	// grandchild-proc watches the test binary, not the fake leader, so
	// it really does outlive the leader and teardown must kill it.
	fmt.Fprintf(os.Stderr, "pdeathsig=%d\n", currentPdeathsig())
	root := os.Getppid()
	if r, err := strconv.Atoi(os.Getenv("CDX_FAKE_DPM_ROOT")); err == nil {
		root = r
	}
	go func() {
		for range time.Tick(200 * time.Millisecond) {
			if syscall.Kill(root, 0) != nil {
				os.Exit(9)
			}
		}
	}()
	if mode == "grandchild-proc" {
		signal.Ignore(syscall.SIGINT, syscall.SIGTERM)
		time.Sleep(time.Hour)
		return 0
	}
	if mode == "fork-then-exit" {
		self, err := os.Executable()
		if err != nil {
			return 4
		}
		gc := exec.Command(self)
		gc.Env = []string{"CDX_FAKE_DPM_MODE=grandchild-proc", "CDX_FAKE_DPM_ROOT=" + strconv.Itoa(os.Getppid())}
		if err := gc.Start(); err != nil {
			return 4
		}
		fmt.Fprintf(os.Stderr, "grandchild=%d\n", gc.Process.Pid)
		return 0
	}
	if mode == "regrp-stay" {
		signal.Ignore(syscall.SIGINT, syscall.SIGTERM)
		buf := make([]byte, 1)
		if _, err := os.Stdin.Read(buf); err != nil {
			return 4
		}
		if _, err := syscall.Setsid(); err != nil {
			return 4
		}
		fmt.Fprintf(os.Stderr, "regrp pgrp=%d sid=%d\n", os.Getpid(), os.Getpid())
		time.Sleep(time.Hour)
		return 0
	}
	if mode == "ignore-int" {
		signal.Ignore(syscall.SIGINT, syscall.SIGTERM)
	} else {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
		go func() { <-sig; os.Exit(0) }()
	}
	if mode == "exit-early" {
		fmt.Fprintln(os.Stderr, "Error: Unknown option '--port'\nUsage: dpm sandbox [options]")
		return 2
	}
	if mode == "addr-in-use" {
		fmt.Fprintln(os.Stderr, "fake dpm: bind: address already in use")
		return 3
	}
	if len(args) == 0 || args[0] != "sandbox" {
		fmt.Fprintln(os.Stderr, "fake dpm: expected 'sandbox'")
		return 2
	}
	flags := map[string]string{}
	for i := 1; i+1 < len(args); i += 2 {
		flags[args[i]] = args[i+1]
	}
	if mode != "no-j4s" {
		fmt.Fprintln(os.Stderr, "Picked up JAVA_TOOL_OPTIONS: "+os.Getenv("JAVA_TOOL_OPTIONS"))
	}
	if mode == "auth-echo-fail" {
		// Simulate a misbehaving child process echoing the injected secret before exiting.
		for _, kv := range os.Environ() {
			// k is the environment variable name; v is its value.
			k, v, _ := strings.Cut(kv, "=")
			if strings.HasPrefix(k, "CDX_SANDBOX_AUTH_SECRET_") {
				fmt.Fprintf(os.Stderr, "simulated auth failure (secret: %s)\n", v)
			}
		}
		return 2
	}
	if mode == "log-file-inspect" {
		fmt.Fprintln(os.Stderr, "log-file-name: "+flags["--log-file-name"])
	}
	if mode == "env-names" || mode == "auth-inspect" {
		// names holds every child environment key so tests can verify allowlist isolation.
		var names []string
		for _, kv := range os.Environ() {
			// k is the environment variable name; v is its value.
			k, v, _ := strings.Cut(kv, "=")
			names = append(names, k)
			if mode == "auth-inspect" && strings.HasPrefix(k, "CDX_SANDBOX_AUTH_SECRET_") {
				// sum proves the child received the exact secret without logging secret bytes.
				sum := sha256.Sum256([]byte(v))
				fmt.Fprintln(os.Stderr, "auth-secret: "+k+"="+hex.EncodeToString(sum[:]))
			}
		}
		sort.Strings(names)
		fmt.Fprintln(os.Stderr, "env-names: "+strings.Join(names, ","))
		if mode == "auth-inspect" {
			fmt.Fprintln(os.Stderr, "auth-argv: "+strings.Join(args, " "))
		}
	}
	port := func(f string) int { n, _ := strconv.Atoi(flags[f]); return n }
	for _, f := range []string{"--ledger-api-port", "--admin-api-port", "--sequencer-public-port",
		"--sequencer-admin-port", "--mediator-admin-port", "--json-api-port"} {
		host := "127.0.0.1"
		if mode == "bind-any" && f == "--json-api-port" {
			host = "0.0.0.0"
		}
		l, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port(f))))
		if err != nil {
			fmt.Fprintln(os.Stderr, "fake dpm: bind:", err)
			return 3
		}
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				keep(c) // hold the fd until exit (no finalizer close)
			}
		}()
	}
	udpHost := "127.0.0.1"
	if mode == "udp-any" {
		udpHost = "0.0.0.0"
	}
	pc, err := net.ListenPacket("udp4", net.JoinHostPort(udpHost, "0"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "fake dpm: udp:", err)
		return 3
	}
	defer func() { _ = pc.Close() }()
	conn, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port("--ledger-api-port"))))
	if err == nil {
		defer func() { _ = conn.Close() }()
	}
	if mode == "grandchild" {
		self, _ := os.Executable()
		gc := exec.Command(self)
		gc.Env = []string{"CDX_FAKE_DPM_MODE=grandchild-proc", "CDX_FAKE_DPM_ROOT=" + strconv.Itoa(os.Getppid())}
		if err := gc.Start(); err != nil {
			return 4
		}
		fmt.Fprintf(os.Stderr, "grandchild=%d\n", gc.Process.Pid)
	}
	delay := 50 * time.Millisecond
	if ms, err := strconv.Atoi(os.Getenv("CDX_FAKE_DPM_DELAY_MS")); err == nil {
		delay = time.Duration(ms) * time.Millisecond
	}
	time.Sleep(delay)
	if mode != "never-ready" {
		ledger := port("--ledger-api-port")
		if mode == "wrong-port" {
			ledger += 1000
		}
		doc := map[string]any{"sandbox": map[string]int{"ledgerApi": ledger,
			"adminApi": port("--admin-api-port"), "jsonApi": port("--json-api-port")}}
		b, _ := json.Marshal(doc)
		pf := flags["--canton-port-file"]
		switch mode {
		case "fifo-portfile":
			if syscall.Mkfifo(pf, 0o600) != nil {
				return 5
			}
		case "symlink-portfile":
			if os.WriteFile(pf+".real", b, 0o600) != nil || os.Symlink(pf+".real", pf) != nil {
				return 5
			}
		default:
			if err := os.WriteFile(pf+".tmp", b, 0o600); err != nil || os.Rename(pf+".tmp", pf) != nil {
				return 5
			}
		}
		if mode == "exit-ready" {
			return 3
		}
	}
	time.Sleep(time.Hour)
	return 0
}

// currentPdeathsig reads the calling process's parent-death signal
// (PR_GET_PDEATHSIG). Used by the fake dpm to prove launch set it.
func currentPdeathsig() int {
	var sig int32
	_, _, e := syscall.Syscall6(syscall.SYS_PRCTL, uintptr(syscall.PR_GET_PDEATHSIG),
		uintptr(unsafe.Pointer(&sig)), 0, 0, 0, 0)
	if e != 0 {
		return -1
	}
	return int(sig)
}
