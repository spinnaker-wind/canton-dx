// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package sandbox

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	sandboxDirPrefix = "cdx-sandbox-"
	ownerFileName    = "owner"
	ownerKeyCount    = 9
)

// ownerRecord is the file written into a sandbox work dir after the
// process group is verified. Sweep uses it to decide whether a leftover
// dir is safe to kill and remove.
type ownerRecord struct {
	OwnerPID, OwnerPgrp, OwnerSid     int
	OwnerStart                        uint64
	LeaderPGID, LeaderPgrp, LeaderSid int
	LeaderStart                       uint64
	BootID                            string
}

// SweepAction is one leftover dir Sweep considered.
type SweepAction struct {
	Dir     string
	Pgid    int
	Killed  bool
	Removed bool
	Detail  string
}

func (a SweepAction) String() string {
	return fmt.Sprintf("%s pgid=%d killed=%v removed=%v (%s)", a.Dir, a.Pgid, a.Killed, a.Removed, a.Detail)
}

// Sweep looks at cdx-sandbox-* entries in tempDir (os.TempDir if
// empty) and, conservatively, SIGKILLs a leftover group and/or
// removes its dir. It never follows
// symlinks, never touches a dir not owned by this uid or not mode
// 0700, and never kills by name or pattern. A group is signalled
// only when the recorded boot_id matches the current boot, the
// recorded owner is dead (pid missing or starttime differs; owner
// liveness does not use owner pgrp/sid) and the recorded leader identity
// (pid+starttime+pgrp+sid) still matches the process at that pgid. Those same fields are
// re-verified inside the 2 s re-kill loop. If the leader is already
// gone or reaped, leftover members are killed by the recorded pgid
// only after every visible member's pgid/sid match the record and
// the member belongs to our uid. A boot_id mismatch never kills. A
// missing or invalid owner record is left alone. It is safe to call
// concurrently with a live Start of ours: a live owner is never
// swept. Members hidden by hidepid=2 or owned by another uid are
// invisible to the /proc walk.
func Sweep(tempDir string) []SweepAction {
	if tempDir == "" {
		tempDir = os.TempDir()
	}
	ents, err := os.ReadDir(tempDir)
	if err != nil {
		return nil
	}
	uid := uint32(os.Getuid())
	var out []SweepAction
	for _, e := range ents {
		if !strings.HasPrefix(e.Name(), sandboxDirPrefix) {
			continue
		}
		if a, ok := sweepDir(filepath.Join(tempDir, e.Name()), uid); ok {
			out = append(out, a)
		}
	}
	return out
}

func sweepDir(path string, uid uint32) (SweepAction, bool) {
	fi, err := os.Lstat(path)
	if err != nil {
		return SweepAction{}, false
	}
	// Never follow a symlink; never inspect a non-directory.
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return SweepAction{}, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uid {
		return SweepAction{}, false // never sweep another uid
	}
	if fi.Mode().Perm() != 0o700 || fi.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return SweepAction{Dir: path, Detail: "mode is not 0700"}, true
	}
	rec, err := readOwnerRecord(filepath.Join(path, ownerFileName))
	if err != nil {
		return SweepAction{Dir: path, Detail: "no valid owner record"}, true
	}
	if !bootIDMatches(rec.BootID) {
		// Never kill: the recorded pgid may now name an unrelated
		// process (pid+starttime is not proof across a reboot when
		// /tmp survives it). If we can read the current boot_id, the
		// dir is a leftover from another boot and can be removed.
		// Removing it assumes TempDir is host-local: a
		// shared TempDir could hold another host's live work dir.
		if _, ok := readBootID(); !ok {
			return SweepAction{Dir: path, Pgid: rec.LeaderPGID, Detail: "cannot read boot_id (not killed)"}, true
		}
		_ = os.RemoveAll(path)
		return SweepAction{Dir: path, Pgid: rec.LeaderPGID, Removed: true, Detail: "boot_id mismatch (not killed)"}, true
	}
	if ownerAlive(rec) {
		return SweepAction{}, false // still ours
	}
	if rec.LeaderPGID <= 1 || rec.LeaderPGID == os.Getpid() {
		return SweepAction{Dir: path, Pgid: rec.LeaderPGID, Detail: "owner dead, leader pgid not killable"}, true
	}
	lst, ok := readStat(rec.LeaderPGID)
	if ok && leaderIdentityMatches(rec, lst) {
		if ourPidInGroup(rec.LeaderPGID) {
			return SweepAction{Dir: path, Pgid: rec.LeaderPGID, Detail: "owner dead, but our pid is in the group (not killed)"}, true
		}
		killGroupBounded(rec, uid)
		_ = os.RemoveAll(path)
		return SweepAction{Dir: path, Pgid: rec.LeaderPGID, Killed: true, Removed: true, Detail: "owner dead, leader starttime+pgrp+sid matched"}, true
	}
	if ok {
		// Pid reused with a different starttime/pgrp/sid: never kill, leave the dir.
		return SweepAction{Dir: path, Pgid: rec.LeaderPGID, Detail: "owner dead, leader identity mismatch (not killed)"}, true
	}
	// Leader pid is gone or reaped. Kill leftover group members by
	// the recorded pgid only after each visible member verifies.
	members, verified := verifiedMembers(rec, uid)
	if !verified {
		return SweepAction{Dir: path, Pgid: rec.LeaderPGID, Detail: "owner dead, leader gone, members not verified (not killed)"}, true
	}
	if len(members) == 0 {
		_ = os.RemoveAll(path)
		return SweepAction{Dir: path, Pgid: rec.LeaderPGID, Removed: true, Detail: "owner dead, leader gone"}, true
	}
	if ourPidInGroup(rec.LeaderPGID) {
		return SweepAction{Dir: path, Pgid: rec.LeaderPGID, Detail: "owner dead, leader gone, but our pid is in the group (not killed)"}, true
	}
	killGroupBounded(rec, uid)
	_ = os.RemoveAll(path)
	return SweepAction{Dir: path, Pgid: rec.LeaderPGID, Killed: true, Removed: true, Detail: "owner dead, leader gone, leftover group killed"}, true
}

// ownerAlive is true when the recorded owner process is still the
// same one: pid and starttime match, and so does boot_id.
// Owner pgrp/sid are recorded but not used for liveness; a live
// owner that later changes group or session is still treated as
// alive. Leader identity keeps the pgrp/sid checks.
func ownerAlive(rec ownerRecord) bool {
	if !bootIDMatches(rec.BootID) || rec.OwnerStart == 0 {
		return false
	}
	st, ok := readStat(rec.OwnerPID)
	return ok && st.start == rec.OwnerStart
}

func leaderIdentityMatches(rec ownerRecord, st procStat) bool {
	return rec.LeaderStart != 0 && st.start == rec.LeaderStart && st.pgrp == rec.LeaderPgrp && st.sid == rec.LeaderSid
}

// ourPidInGroup is true if this process is in pgid, or if the member
// list cannot be read (fail closed: do not signal the group).
func ourPidInGroup(pgid int) bool {
	m, err := groupMembers(pgid)
	if err != nil {
		return true
	}
	for _, p := range m {
		if p == os.Getpid() {
			return true
		}
	}
	return false
}

// verifiedMembers returns the live non-zombie members of the recorded
// pgid whose pgrp and sid match the record and whose /proc uid is
// ours. If any visible member fails that check, or the member list
// cannot be read, ok is false and Sweep must not group-signal.
func verifiedMembers(rec ownerRecord, uid uint32) (members []int, ok bool) {
	m, err := groupMembers(rec.LeaderPGID)
	if err != nil {
		return nil, false
	}
	out := make([]int, 0, len(m))
	for _, pid := range m {
		st, rok := readStat(pid)
		if !rok || st.pgrp != rec.LeaderPGID || st.sid != rec.LeaderSid {
			return nil, false
		}
		pu, uok := procUID(pid)
		if !uok || pu != uid {
			return nil, false
		}
		out = append(out, pid)
	}
	return out, true
}

// canRekill is the re-check used inside the 2 s re-kill loop:
// boot_id must still match, this process must not be in the group,
// and either the leader identity still matches or (if the leader is
// gone) every visible leftover member still verifies.
func canRekill(rec ownerRecord, uid uint32) bool {
	if !bootIDMatches(rec.BootID) || ourPidInGroup(rec.LeaderPGID) {
		return false
	}
	lst, ok := readStat(rec.LeaderPGID)
	if ok {
		return leaderIdentityMatches(rec, lst)
	}
	_, ok = verifiedMembers(rec, uid)
	return ok
}

func killGroupBounded(rec ownerRecord, uid uint32) {
	_ = syscall.Kill(-rec.LeaderPGID, syscall.SIGKILL)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !canRekill(rec, uid) {
			return
		}
		m, err := groupMembers(rec.LeaderPGID)
		if err != nil || len(m) == 0 {
			return
		}
		_ = syscall.Kill(-rec.LeaderPGID, syscall.SIGKILL)
		time.Sleep(50 * time.Millisecond)
	}
}

func (s *Sandbox) writeOwnerRecord() error {
	if !s.verified || s.pid <= 0 || s.leaderStart == 0 {
		return fmt.Errorf("sandbox: refusing to write an owner record without a verified leader starttime")
	}
	lst, ok := readStat(s.pid)
	if !ok || lst.start != s.leaderStart || lst.pgrp != s.pid || lst.sid != s.pid {
		return fmt.Errorf("sandbox: refusing to write an owner record without a verified leader pgrp/sid")
	}
	ost, ok := readStat(os.Getpid())
	if !ok || ost.start == 0 || ost.pgrp <= 0 || ost.sid <= 0 {
		return fmt.Errorf("sandbox: cannot read owner starttime/pgrp/sid")
	}
	boot, ok := readBootID()
	if !ok {
		return fmt.Errorf("sandbox: cannot read boot_id")
	}
	body := fmt.Sprintf("owner_pid=%d\nowner_start=%d\nowner_pgrp=%d\nowner_sid=%d\nleader_pgid=%d\nleader_start=%d\nleader_pgrp=%d\nleader_sid=%d\nboot_id=%s\n",
		os.Getpid(), ost.start, ost.pgrp, ost.sid, s.pid, s.leaderStart, lst.pgrp, lst.sid, boot)
	path := filepath.Join(s.work, ownerFileName)
	fd, err := syscall.Open(path, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return fmt.Errorf("sandbox: owner record: %w", err)
	}
	f := os.NewFile(uintptr(fd), path)
	_, werr := f.Write([]byte(body))
	cerr := f.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(path)
		if werr != nil {
			return fmt.Errorf("sandbox: owner record: %w", werr)
		}
		return fmt.Errorf("sandbox: owner record: %w", cerr)
	}
	return nil
}

func readOwnerRecord(path string) (ownerRecord, error) {
	f, err := openRegular(path)
	if err != nil {
		return ownerRecord{}, err
	}
	defer func() { _ = f.Close() }()
	got := map[string]string{}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<12)
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return ownerRecord{}, fmt.Errorf("sandbox: bad owner record")
		}
		if _, dup := got[k]; dup {
			return ownerRecord{}, fmt.Errorf("sandbox: bad owner record")
		}
		got[k] = v
	}
	if err := sc.Err(); err != nil {
		return ownerRecord{}, err
	}
	if len(got) != ownerKeyCount {
		return ownerRecord{}, fmt.Errorf("sandbox: bad owner record")
	}
	pid, e1 := strconv.Atoi(got["owner_pid"])
	opgrp, e2 := strconv.Atoi(got["owner_pgrp"])
	osid, e3 := strconv.Atoi(got["owner_sid"])
	pgid, e4 := strconv.Atoi(got["leader_pgid"])
	lpgrp, e5 := strconv.Atoi(got["leader_pgrp"])
	lsid, e6 := strconv.Atoi(got["leader_sid"])
	ostart, e7 := strconv.ParseUint(got["owner_start"], 10, 64)
	lstart, e8 := strconv.ParseUint(got["leader_start"], 10, 64)
	boot := got["boot_id"]
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || e6 != nil || e7 != nil || e8 != nil ||
		pid <= 0 || opgrp <= 0 || osid <= 0 || pgid <= 0 || lpgrp <= 0 || lsid <= 0 || ostart == 0 || lstart == 0 || !validBootID(boot) ||
		lpgrp != pgid || lsid != pgid {
		return ownerRecord{}, fmt.Errorf("sandbox: bad owner record")
	}
	return ownerRecord{
		OwnerPID: pid, OwnerPgrp: opgrp, OwnerSid: osid, OwnerStart: ostart,
		LeaderPGID: pgid, LeaderPgrp: lpgrp, LeaderSid: lsid, LeaderStart: lstart,
		BootID: boot,
	}, nil
}
