// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package runmodel holds the plain data types and size caps that describe
// an in-memory scenario run: Scenario, Step, Create, Exercise and the three
// DAR caps. It exists so code that only needs to describe or validate a
// scenario (internal/scenario and, through it, the read-only MCP server of
// milestone M4) does not have to link internal/runner, which drags in the
// ledger HTTP client (net, net/http, crypto/tls) and the generated protobuf
// code (unsafe).
//
// Design rules (M4 slice S3, decision M4S3-D10):
//
//   - The package imports nothing outside the standard library and has no
//     functions or methods; it is data and constants only.
//   - The runner package re-exports every name here as a type alias or a
//     constant of the same value, so runner.Scenario, runner.Step,
//     runner.Create, runner.Exercise, runner.MaxDARBytes, runner.MaxDARCount
//     and runner.MaxDARAggregateBytes are the very same types and values as
//     before. No caller changes behavior and no conversion is needed.
//   - A guard test in internal/mcpserver pins that the guarded closure of
//     the MCP server contains no net, net/http or runtime/cgo.
//
// The doc comments below are the original runner comments, moved verbatim;
// words such as checkDeps, RunWith and Deps refer to internal/runner.
package runmodel

// MaxDARBytes is the largest DAR file, in bytes, that RunWith reads
// from the workspace: 32 MiB. It is a conservative default, not a
// ledger limit. It exists so a wrong path or a huge file cannot make
// the runner hold an unbounded upload in memory.
const MaxDARBytes = 32 << 20

// MaxDARCount is the largest number of DAR files a single scenario
// may list: 16. It is a conservative default, not a ledger limit.
// It exists so a typo or a hostile document cannot force the runner
// to hold an unbounded number of archives in memory. Sixteen is far
// above the corpus need (one test model plus a few libraries).
// Tune by changing this constant only.
const MaxDARCount = 16

// MaxDARAggregateBytes is the largest combined size, in bytes, of
// every DAR in one scenario: 64 MiB, twice the per-file limit. It
// exists so N files each under MaxDARBytes cannot still exhaust
// memory when they are all held and then uploaded. Tune by
// changing this constant only.
const MaxDARAggregateBytes = 64 << 20

// MaxParticipants is the maximum number of local Canton participants a
// single multi-participant scenario may declare: 4. Each extra participant
// allocates three additional loopback TCP ports (Ledger API, Admin API,
// and JSON Ledger API) and an in-memory participant instance inside the
// sandbox JVM, so this cap keeps local and CI resource use bounded.
const MaxParticipants = 4

// Participant declares one local Canton participant node and the scenario
// parties hosted on it. In a multi-participant scenario, every declared
// party in Scenario.Parties must appear in exactly one Participant.Parties
// list. The zero value is empty and invalid when listed in
// Scenario.Participants.
type Participant struct {
	// Name is the scenario author's logical label for this participant,
	// for example "bank" or "counterparty". Format: 1 to 32 ASCII
	// characters matching ^[A-Za-z][A-Za-z0-9_-]*$, unique within
	// Scenario.Participants. It is used for routing and diagnostics only
	// and never written into generated Canton HOCON or bootstrap files.
	Name string
	// Parties are the scenario party names hosted on this participant,
	// for example ["Alice"] or ["Bob", "Carol"]. Each name must be
	// declared in Scenario.Parties and assigned to no other participant.
	Parties []string
}

// Scenario is an in-memory list of steps (not YAML; this package does
// not parse YAML). Run validates every step id before it allocates
// parties or submits commands.
type Scenario struct {
	// Name is the JUnit suite name and every case's classname.
	Name string
	// Participants is the optional multi-participant topology declared
	// by the scenario. When nil or empty, the scenario runs against a
	// single sandbox participant (Tier T2) with unchanged behavior and
	// byte-identical golden reports. When non-empty, it holds 2 to
	// MaxParticipants entries that partition Parties into disjoint
	// hosting sets (Tier T3).
	Participants []Participant
	// Parties are scenario names (Alice, Bank) allocated in order
	// through parties.Allocate before the first step runs.
	Parties []string
	// Steps is the create/exercise sequence. At least one is required.
	// IDs must be unique and satisfy selector.ValidStep.
	Steps []Step
	// DARs are workspace-relative DAR file paths. RunWith reads each
	// through safeio.ReadFile under Deps.Workspace and uploads them in
	// order before allocating any party. That read opens the path
	// afresh, so a file swapped after any earlier check is read as
	// it then is. A list longer than MaxDARCount is refused by
	// checkDeps. A set whose combined size exceeds
	// MaxDARAggregateBytes is refused while reading, before any
	// upload. Mutually exclusive with
	// DARData: checkDeps refuses a scenario that sets both.
	DARs []string
	// DARData is DAR file content the caller has already read, for
	// example from scenario.ReadDARs through
	// scenario.Document.ToRunnerWithDARs. When it is non-empty,
	// RunWith uploads each entry in order before allocating any
	// party and opens no path: DARs and Deps.Workspace are not read
	// for DARs. A Deps.Uploader is required. Mutually exclusive
	// with DARs: checkDeps refuses a scenario that sets both. The
	// runner does not check an entry's per-file size or content
	// against MaxDARBytes; the precondition is that ReadDARs
	// already refused an empty file and one over MaxDARBytes.
	// checkDeps does refuse a DARData list longer than
	// MaxDARCount, and a combined length over
	// MaxDARAggregateBytes, because any caller can fill DARData
	// without going through ReadDARs. Unit: bytes.
	DARData [][]byte
}

// Step is one create or one exercise. Exactly one of Create or
// Exercise must be set; ActAs must be non-empty. ID is the JUnit
// case name and the suffix of the ledger commandId.
type Step struct {
	// ID is a selector.ValidStep identifier. It is unique within
	// the scenario. Run rejects values such as "step 1" before
	// talking to the ledger.
	ID string
	// ActAs is a list of scenario party names, resolved to ledger
	// party ids just before submit.
	ActAs []string
	// Create, if set, is a template create. Mutually exclusive with Exercise.
	Create *Create
	// Exercise, if set, is a choice exercise. Mutually exclusive with Create.
	Exercise *Exercise
	// Disclose lists the created-contract selectors
	// ($step.created[Template]) this exercise step has explicitly
	// disclosed to it. The scenario loader fills it. The runner sends
	// each contract's created-event blob as a disclosed contract on
	// submit (see disclosure). Nil means no disclosure.
	Disclose []string
	// Fails marks whether this step is expected to fail, which only a
	// ledger rejection (see isRejection) satisfies. A substitution or
	// selector error, or unparseable events, is a hard failure. On a
	// step marked Fails, a hard-failure answer (see isHardAnswer) is
	// also a hard failure. Any other submit error that is not a ledger
	// rejection is inconclusive. False (the zero value) requires the
	// step to commit; true requires it not to commit.
	Fails bool
}

// Create is a template create with JSON-like arguments. Template is
// Normalize'd to the JSON API v2 form before submit. Argument values
// may contain $Party or typed selectors; substitution happens before
// the command is encoded.
type Create struct {
	// Template is Module:Entity or a package-qualified id. A bare
	// package name is rewritten to #name:Module:Entity.
	Template string
	// Args is the createArguments object. $Name and $step... tokens
	// in string values are substituted.
	Args map[string]any
}

// Exercise is a choice exercise. Contract is a typed selector or a
// literal contract id. A $step.result used as Contract must resolve
// to a string; a non-string JSON result is rejected.
type Exercise struct {
	// Contract is a literal contract id or a $step.created[...] /
	// $step.result selector. It is resolved just before submit.
	Contract string
	// Choice is the Daml choice name, sent as-is.
	Choice string
	// Args is the choiceArgument object, with the same substitution
	// rules as Create.Args.
	Args map[string]any
	// Interface is the optional interface identifier of a direct
	// interface exercise, as written in the scenario's exercise
	// "interface" key. Empty means an ordinary template exercise.
	Interface string
}
