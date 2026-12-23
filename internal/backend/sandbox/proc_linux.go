// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package sandbox

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ErrNotLoopback: a group socket is not loopback-only, or the group has
// no live leader or no TCP listener to check.
var ErrNotLoopback = errors.New("sandbox: non-loopback socket")

// SocketReport counts the group's inet sockets seen by CheckLoopback.
// Listeners, Established and Other are TCP; Datagram counts UDP, raw
// and ICMP sockets.
type SocketReport struct {
	Listeners, Established, Other, Datagram int
	Bad                                     []string // "proto local -> remote (state XX)"
}

// groupMembers returns live (non-zombie) pids in process group pgid.
func groupMembers(pgid int) ([]int, error) {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return nil, fmt.Errorf("sandbox: %w", err)
	}
	var out []int
	for _, e := range ents {
		if pid, err := strconv.Atoi(e.Name()); err == nil {
			if st, pg, ok := statOf(pid); ok && pg == pgid && st != "Z" {
				out = append(out, pid)
			}
		}
	}
	return out, nil
}

// procStat is the part of /proc/<pid>/stat the package uses.
type procStat struct {
	state           string
	ppid, pgrp, sid int
	start           uint64 // field 22, starttime in clock ticks since boot
}

// readStat parses /proc/<pid>/stat after the last ')', because comm
// may contain spaces or parentheses.
func readStat(pid int) (procStat, bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	i := strings.LastIndexByte(string(b), ')')
	if err != nil || i < 0 {
		return procStat{}, false
	}
	f := strings.Fields(string(b[i+1:])) // field 3 (state) is f[0]
	if len(f) < 20 {
		return procStat{}, false
	}
	ppid, e1 := strconv.Atoi(f[1])
	pg, e2 := strconv.Atoi(f[2])
	sid, e3 := strconv.Atoi(f[3])
	start, e4 := strconv.ParseUint(f[19], 10, 64)
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
		return procStat{}, false
	}
	return procStat{state: f[0], ppid: ppid, pgrp: pg, sid: sid, start: start}, true
}

// readBootID returns the kernel boot_id (UUID) from
// /proc/sys/kernel/random/boot_id. A missing, unreadable or
// malformed value is reported as not ok.
func readBootID() (string, bool) {
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", false
	}
	s := strings.TrimSpace(string(b))
	if !validBootID(s) {
		return "", false
	}
	return s, true
}

// validBootID is true for an 8-4-4-4-12 hex UUID, the form Linux
// writes to boot_id.
func validBootID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
				return false
			}
		}
	}
	return true
}

func bootIDMatches(rec string) bool {
	id, ok := readBootID()
	return ok && rec != "" && rec == id
}

// procUID is the uid of /proc/<pid> itself (Lstat, no follow).
func procUID(pid int) (uint32, bool) {
	fi, err := os.Lstat("/proc/" + strconv.Itoa(pid))
	if err != nil {
		return 0, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Uid, true
}

// statOf returns state and pgrp from /proc/<pid>/stat.
func statOf(pid int) (state string, pgrp int, ok bool) {
	st, ok := readStat(pid)
	return st.state, st.pgrp, ok
}

// exitedZombie reports whether pid has fully exited but is not reaped
// (state Z and no thread left besides the leader), and whether it is
// provably our own child started at start (ppid == os.Getpid() and the
// starttime matches). Nothing else can reap our own child, so that
// zombie pins the pid and pgid just as waitid(WNOWAIT) does. A Z
// leader with live threads (the leader thread called
// pthread_exit) has not exited, so exited is false and callers keep
// waiting; teardown then still treats it as alive and can SIGKILL the
// group, and cmd.Wait is never called on a live process. If the task
// list cannot be read, it reports exited but not pinned (fail closed:
// no group signal).
func exitedZombie(pid int, start uint64) (exited, pinned bool) {
	st, ok := readStat(pid)
	if !ok || st.state != "Z" {
		return false, false
	}
	tasks, err := os.ReadDir("/proc/" + strconv.Itoa(pid) + "/task")
	if err != nil {
		return true, false
	}
	for _, t := range tasks {
		if t.Name() != strconv.Itoa(pid) {
			return false, false
		}
	}
	return true, start != 0 && st.start == start && st.ppid == os.Getpid()
}

// confirmExitedZombie is the non-WNOWAIT fallback's pin decision.
// After /proc first shows a fully exited, unreaped
// leader, it waits 20 ms and reads the stat and task list again
// before reporting exited. A lone live thread could spawn a new
// thread and exit while getdents is running, so one snapshot can
// miss both and would otherwise pin while a thread is still alive.
// If the second look no longer shows a fully exited leader (a thread
// appeared, or the pid vanished), it reports not exited so the
// caller keeps polling or fails closed.
func confirmExitedZombie(pid int, start uint64) (exited, pinned bool) {
	return confirmExitedZombieAfter(pid, start, func() { time.Sleep(20 * time.Millisecond) })
}

func confirmExitedZombieAfter(pid int, start uint64, pause func()) (exited, pinned bool) {
	exited, _ = exitedZombie(pid, start)
	if !exited {
		return false, false
	}
	if pause != nil {
		pause()
	}
	return exitedZombie(pid, start)
}

// procGone is true when /proc/<pid> (or a file under it) has already
// disappeared, which is normal if the member exited during a scan.
func procGone(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH)
}

// netTables are the /proc/<pid>/net tables CheckLoopback reads. tcp
// must exist; the others may be absent (no IPv6, no raw support).
var netTables = []string{"tcp", "tcp6", "udp", "udp6", "raw", "raw6", "icmp", "icmp6"}

// CheckLoopback checks every inet socket (TCP, UDP, raw and ICMP)
// held by a member of group pgid: fd -> socket inode -> the tables in
// /proc/<pgid>/net/, the group leader's network namespace. The
// leader must be a live member, and a member in another
// network namespace is reported as Bad. TCP listeners need a loopback
// local address; every other socket needs a loopback local address and
// a loopback or unspecified remote.
func CheckLoopback(pgid int) (SocketReport, error) {
	var rep SocketReport
	pids, err := groupMembers(pgid)
	if err != nil {
		return rep, err
	}
	if len(pids) == 0 {
		return rep, fmt.Errorf("%w: process group %d has no members", ErrNotLoopback, pgid)
	}
	leader := "/proc/" + strconv.Itoa(pgid)
	leaderNS, err := os.Readlink(leader + "/ns/net")
	if !slices.Contains(pids, pgid) || err != nil {
		return rep, fmt.Errorf("%w: group leader %d is not a live member of its group", ErrNotLoopback, pgid)
	}
	inodes := map[string]bool{}
	for _, p := range pids {
		scanMember(p, "/proc/"+strconv.Itoa(p), leaderNS, inodes, &rep)
	}
	for _, tbl := range netTables {
		if err := scanTable(leader+"/net/"+tbl, tbl, inodes, &rep); err != nil {
			return rep, err
		}
	}
	if rep.Listeners == 0 {
		return rep, fmt.Errorf("%w: process group %d has no TCP listener", ErrNotLoopback, pgid)
	}
	if len(rep.Bad) > 0 {
		return rep, fmt.Errorf("%w: %s", ErrNotLoopback, strings.Join(rep.Bad, "; "))
	}
	return rep, nil
}

// scanMember collects socket inodes from one group member and
// records namespace or permission problems on rep. A member that
// exits during the scan (ENOENT/ESRCH) is skipped. An unreadable
// fd directory or ns/net (for example EACCES after a setuid exec)
// is reported as Bad: fail closed.
func scanMember(pid int, procDir, leaderNS string, inodes map[string]bool, rep *SocketReport) {
	ns, err := os.Readlink(procDir + "/ns/net")
	switch {
	case err == nil && ns != leaderNS:
		rep.Bad = append(rep.Bad, fmt.Sprintf("pid %d is in another network namespace", pid))
		return
	case err != nil && !procGone(err):
		rep.Bad = append(rep.Bad, fmt.Sprintf("pid %d: cannot read ns/net: %s", pid, err))
		return
	}
	ents, err := os.ReadDir(procDir + "/fd/")
	if err != nil {
		if !procGone(err) {
			rep.Bad = append(rep.Bad, fmt.Sprintf("pid %d: cannot read fd: %s", pid, err))
		}
		return
	}
	for _, e := range ents {
		l, _ := os.Readlink(procDir + "/fd/" + e.Name())
		if in, ok := strings.CutPrefix(l, "socket:["); ok {
			inodes[strings.TrimSuffix(in, "]")] = true
		}
	}
}

// scanTable reads one /proc/<pid>/net table. All of them share the
// "sl local rem st ... uid timeout inode" layout (inode is field 9).
func scanTable(path, proto string, inodes map[string]bool, rep *SocketReport) error {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) && proto != "tcp" {
		return nil // no IPv6, raw or ping support
	} else if err != nil {
		return fmt.Errorf("sandbox: %w", err)
	}
	defer func() { _ = f.Close() }()
	tcp := strings.HasPrefix(proto, "tcp")
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		fl := strings.Fields(sc.Text()) // header line has "inode" at [9]
		if len(fl) < 10 || !inodes[fl[9]] {
			continue
		}
		local, err1 := parseHexAddr(fl[1])
		remote, err2 := parseHexAddr(fl[2])
		if err1 != nil || err2 != nil {
			return fmt.Errorf("sandbox: bad line in %s", path)
		}
		ok := local.IP.IsLoopback()
		switch {
		case !tcp: // udp, raw, icmp: no listen state; raw/icmp "port" is the protocol or id
			rep.Datagram++
			ok = ok && (remote.IP.IsUnspecified() || remote.IP.IsLoopback())
		case fl[3] == "0A":
			rep.Listeners++
		case fl[3] == "01":
			rep.Established++
			ok = ok && remote.IP.IsLoopback()
		default:
			rep.Other++
			ok = ok && (remote.IP.IsUnspecified() || remote.IP.IsLoopback())
		}
		if !ok {
			rep.Bad = append(rep.Bad, fmt.Sprintf("%s %s -> %s (state %s)", proto, local, remote, fl[3]))
		}
	}
	return sc.Err()
}

// parseHexAddr decodes "HEXIP:HEXPORT" from a /proc/net table; the IP
// is in host-order (little-endian on amd64/arm64) 32-bit words.
func parseHexAddr(s string) (*net.TCPAddr, error) {
	ipHex, portHex, _ := strings.Cut(s, ":")
	raw, err := hex.DecodeString(ipHex)
	if err != nil || (len(raw) != 4 && len(raw) != 16) {
		return nil, fmt.Errorf("bad address %q", s)
	}
	for i := 0; i < len(raw); i += 4 {
		raw[i], raw[i+1], raw[i+2], raw[i+3] = raw[i+3], raw[i+2], raw[i+1], raw[i]
	}
	port, err := strconv.ParseUint(portHex, 16, 16)
	if err != nil {
		return nil, fmt.Errorf("bad port %q", s)
	}
	return &net.TCPAddr{IP: net.IP(raw), Port: int(port)}, nil
}
