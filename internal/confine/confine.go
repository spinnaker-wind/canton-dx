// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package confine is the kernel confinement of "cdx mcp" (M4 slice S10; design
// note docs/internal/design/m4-mcp-readonly.md section 14; plan 4.7).
//
// # What it does, in one paragraph
//
// On linux/amd64 and linux/arm64 [Apply] installs a seccomp-BPF filter on
// every thread of the process, once, before the server reads its first byte of
// input. After that the process can no longer create another process, open or
// use a network or local socket, write to a file (it can only write to
// descriptors it already has), or use the kernel features that would let it
// undo that (ptrace, io_uring, mount, namespaces, loading a second seccomp
// program ...). A forbidden call does not return an error: the kernel kills
// the whole process with SIGSYS. The client sees the end of its pipe; the
// kernel audit log (type=SECCOMP) or dmesg names the call. Apply also puts a
// ceiling on the process's memory.
//
// # What it is not
//
// It is NOT a sandbox. It bounds process creation, network access, write-class
// file operations and the kernel's escape hatches. It does not decide which
// files may be READ: that is the job of internal/safeio and the workspace pin
// of internal/mcpfs. A later Landlock layer (Linux 5.13 and newer) could do
// that; it is not part of M4. The words "sandbox" and "isolated" must not be
// used for it in the documentation.
//
// # Platforms (design note 14.1)
//
// [Decide] is the pure rule; [Apply] is what the process runs.
//
//	linux/amd64, linux/arm64 PlanInstall: filter installed; any failure is a
//	                         hard start failure (V7, exit 2). No opt-out, no
//	                         switch.
//	linux, any other arch    PlanRefuse: V8, exit 2. An untested filter must
//	                         not be a hard-start filter. The binary still
//	                         builds there, but "cdx mcp" refuses to start.
//	darwin, windows, other   PlanUnavailable: V9 on stderr, the process
//	                         continues unconfined, as designed. The
//	                         documentation says so plainly.
//
// # Files of this package
//
//   - confine.go (this file): the documentation, [Decide], [Outcome] and the
//     two memory numbers.
//   - confine_linux.go: the parts that need only the standard library and
//     build on every Linux architecture: the check of inherited descriptors and
//     the all-threads read-back [VerifyAllThreads].
//   - confine_linux_seccomp.go: the shared seccomp-BPF assembler, condition
//     blocks, install sequence, and [Apply] for linux/amd64 and linux/arm64.
//     Together with confine_linux_amd64.go and confine_linux_arm64.go, this
//     package is the only one that imports golang.org/x/sys/unix (guard G1).
//   - confine_linux_amd64.go: the linux/amd64 architecture preamble
//     (AUDIT_ARCH_X86_64 and x32 rejection), arch_prctl condition, and allowlist.
//   - confine_linux_arm64.go: the linux/arm64 architecture preamble
//     (AUDIT_ARCH_AARCH64) and generic-table allowlist.
//   - confine_linux_other.go: [Apply] for Linux on any other architecture.
//   - confine_other.go: [Apply] for every other operating system.
//
// # Where it is called
//
// Only cmd/cdx/mcpcmd.go calls [Apply], once, after the flags and the
// workspace have been checked and before the server runs. Guard G4 pins that
// call. The in-process tests of cmd/cdx never reach it (every refusal comes
// first), because a filter installed into a test process would kill the test.
package confine

// SoftMemoryLimit is the soft memory limit, in bytes, that [Apply] gives the Go
// runtime (debug.SetMemoryLimit): 256 MiB. The collector works harder as the
// heap approaches it; it is a target, not a hard wall. Provisional value of
// design note 11.2, confirmed by the measurement in the S10 request.
const SoftMemoryLimit = 256 << 20

// AddressSpaceLimit is the hard ceiling, in bytes, on the process's address
// space (RLIMIT_AS) that [Apply] sets on Linux: 2 GiB. An allocation beyond
// it fails inside the Go runtime, which then ends the process with its
// "out of memory" fatal error instead of letting a hostile input grow the
// process without bound. [Apply] only ever lowers a limit, never raises one.
const AddressSpaceLimit = 2 << 30

// Plan is what a platform must do about confinement (see [Decide]).
type Plan int

const (
	// PlanInstall: install the filter and treat any failure as fatal.
	PlanInstall Plan = iota
	// PlanRefuse: refuse to start (unsupported architecture).
	PlanRefuse
	// PlanUnavailable: there is no kernel confinement; say so and continue.
	PlanUnavailable
)

// Decide returns the plan for an operating system and architecture, given as
// the names runtime.GOOS and runtime.GOARCH use. It is a pure function so that
// a table test can try every platform without running on it (proof (h) of the
// design note).
func Decide(goos, goarch string) Plan {
	if goos != "linux" {
		return PlanUnavailable
	}
	if goarch == "amd64" || goarch == "arm64" {
		return PlanInstall
	}
	return PlanRefuse
}

// Outcome is what [Apply] reports. The caller maps it to a stderr line of the
// vocabulary and an exit code.
type Outcome int

const (
	// Confined: the filter is installed on every thread and verified. The
	// process continues (no line).
	Confined Outcome = iota
	// Failed: this platform needs the filter and it could not be installed or
	// verified (V7, exit 2). Nothing may be served.
	Failed
	// Unsupported: Linux on an architecture without a filter (V8, exit 2).
	Unsupported
	// Unavailable: no kernel confinement on this operating system (V9, then
	// continue).
	Unavailable
)

// String returns the name of the outcome, for test messages.
func (o Outcome) String() string {
	switch o {
	case Confined:
		return "Confined"
	case Failed:
		return "Failed"
	case Unsupported:
		return "Unsupported"
	case Unavailable:
		return "Unavailable"
	}
	return "Outcome(?)"
}
