// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package sandbox runs one `dpm sandbox` per test suite, as described
// in docs/adr/0007-sandbox-backend.md.
//
// Each sandbox gets an explicit, disjoint block of six ports, passed
// as --ledger-api-port, --admin-api-port, --sequencer-public-port,
// --sequencer-admin-port, --mediator-admin-port and --json-api-port,
// plus --canton-port-file and --log-file-name (both inside the
// per-sandbox 0700 temp directory so Canton's rolling logback appender
// never collides on <Dir>/log/canton.log across runs or UTC midnight).
// Readiness means the port file parses and
// names the requested ledgerApi port. The process runs in its own
// session (setsid); its pgid must equal its pid before any
// process-group signal is sent. If that check fails, teardown signals
// the exact child pid only and every wait is bounded. The leader is
// not reaped until the last group signal has been sent, so the pgid
// cannot be reused under us.
// Every inet socket of the group (TCP, UDP, raw, ICMP) must be
// loopback-only after start and again before stop, read from the
// group leader's network namespace, and the JVM
// must report -XX:-UseBASE64Intrinsics. A member whose /proc fd
// directory or ns/net cannot be read (EACCES, for example after a
// setuid exec) is reported as Bad: the check fails closed.
// Socket inodes that match no inet table are not counted: AF_PACKET,
// netlink, unix, and an inet socket created in another netns and
// then passed in.
// The child gets a sanitized environment: an exact parent allowlist,
// Config.Env keys from a small allowlist only (credentials, LD_*, JVM
// option overrides and test hooks are denied), DPM_AUTO_INSTALL=false
// and the J4S flag forced. When Config.Auth is set, Start writes a
// mode-0600 HOCON file inside the sandbox scratch directory with a
// ${?VAR} placeholder (never the literal secret), passes "-c <file>" to
// dpm, and injects only that single generated environment variable into
// the child while keeping Config.Env deny rules intact. The variable is
// assembled at exec time and cleared off the child command before Start
// returns. The signing key is not left on a field fmt can walk.
// Formatting an AuthConfig or a *Sandbox redacts that key for every verb.
//
// Start retries at most once, only when the failure happened before
// ready and the sanitized log tail shows "address already in use".
// The retry uses a fresh block from Config.NextPorts, never the same
// one, and only after the first attempt's teardown has completed.
// It never retries when ctx.Err() is set (including a context
// cancelled with a custom cause), or on a port mismatch, an
// unverified pgid, a teardown failure, a missing JVM flag, or a
// non-loopback socket.
//
// Orphans: Pdeathsig=SIGKILL is set on the leader first (cheap, but
// it fires when the parent *thread* exits, which matters with
// LockOSThread, and it covers only the leader, not a JVM in the
// group). The child is started from a dedicated OS thread that stays
// locked until teardown reaps the leader, so Pdeathsig does not fire
// just because Start's caller returned. A conservative stale-sandbox
// sweep is the backstop: only
// cdx-sandbox-* dirs in our own TempDir, owned by our uid, mode
// 0700, not symlinks; an owner record written once the group is
// verified (boot_id, owner pid+starttime+pgrp+sid, sandbox
// pgid+starttime+pgrp+sid). Owner liveness is judged on
// pid+starttime+boot_id only; pgrp/sid checks stay on the
// leader. Kill only when the current boot_id matches,
// the owner is dead (pid missing or starttime differs) AND the
// recorded leader identity still matches, and re-verify those
// fields inside the 2 s re-kill loop; if the leader is already
// gone or reaped, SIGKILL leftover members by the recorded pgid
// only after every visible member's pgid/sid match the record
// and the member is our uid; if boot_id differs, never kill, and
// removing the leftover dir assumes TempDir is host-local;
// SIGKILL only that group, never by name or pattern; log what
// was swept; never sweep another uid.
// Members hidden by hidepid=2, or owned by another uid, are
// invisible to the /proc walk: Sweep cannot verify or
// count them. A group signal to members owned by another uid
// gets EPERM without CAP_KILL.
//
// Process control reads Linux /proc, so Start is only built on Linux.
// waitid(WNOWAIT) is used only on 64-bit arches with a verified
// siginfo_t layout. Other Linux arches poll /proc instead: the
// leader is pinned only when it is provably our own fully exited,
// unreaped child (state Z, no live thread, our pid as ppid, recorded
// starttime), and they never group-signal when the leader status is
// unknown. Before pinning, the fallback re-reads the stat and
// task list once after 20 ms. A leader thread that exits while
// other threads run is not treated as exited on either path, so
// cmd.Wait is never called on a live process. Ports and port-file
// parsing are portable.
package sandbox
