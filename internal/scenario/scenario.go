// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/runmodel"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/selector"
)

// MaxScenarioBytes is the cap on a scenario document read from a
// file or an io.Reader: 262,144 bytes (256 KiB). The value is
// fixed for this package; raising it needs a deliberate change,
// because a larger cap lets a hostile input use more memory before
// the parser runs.
const MaxScenarioBytes int64 = 256 << 10

// Document is a parsed scenario ready for pre-boot checks. It is
// not YAML: a test constructs it as a Go value, or a [Loader]
// produces it from already-capped bytes. Fields the in-memory
// runner type does not yet hold (DAR paths, users, and secrets)
// live here so [Validate] can check them without editing the
// runner. The zero value is an empty document with no steps,
// parties, users, secrets, or DARs; [Validate] rejects a
// document with no steps. After the slices and [Secrets] holder
// are filled, concurrent readers are safe if those values are
// not mutated.
type Document struct {
	// Version is the scenario format identifier supplied by the
	// document, for example "1". Valid values: any string,
	// including empty when the caller built the document in
	// memory and has no format tag. It is not interpreted by
	// [Validate] or [Document.ToRunner]; it exists so a parser
	// can record the version it saw. [YAMLLoader] sets it to
	// "1", the only version it accepts.
	Version string

	// Name is the human-facing title of the scenario, used as
	// the runner suite name. Format: a short free-text label,
	// for example "create-and-archive". Valid values: any
	// string, including empty. It exists so [Document.ToRunner]
	// can fill runmodel.Scenario.Name without a second input.
	Name string

	// Participants is the optional multi-participant topology declared
	// by the scenario. When empty, the scenario runs against a single
	// sandbox participant. When non-empty, [Validate] and
	// [ValidateStatic] enforce that 2 to [runmodel.MaxParticipants]
	// participants partition [Document.Parties] and that every step's
	// ActAs parties share one participant.
	Participants []runmodel.Participant

	// Parties are the declared scenario party names, such as
	// "Alice" or "Bank", that steps may act as. Order is the
	// allocation order the runner will use. Valid values: zero
	// or more non-empty names, each unique in the list; a name
	// must appear here before a step may refer to it. It exists
	// so [Validate] can reject an ActAs entry that was never
	// declared, and so it can reject an empty or repeated name.
	Parties []string

	// Users are the optional declared user identifiers that a
	// step may name, for example "Alice". Valid values: zero or
	// more identifiers; a step's User, when set, must be a
	// legal Ledger API user id and must match one of these
	// exactly. It exists so [Validate] can reject a user
	// reference that was never declared or is not a legal id.
	Users []string

	// Secrets holds optional named secret values behind a
	// closure (see [NewSecrets]) so that formatting a
	// Document, a *Document, or a struct that contains one
	// never prints a secret value or key. The holder has no
	// Format or String method and contains only a func field,
	// so a raw-field dump (including %p, %T, %w on a
	// non-error, and a bad verb, which do not call Formatter
	// or Stringer) shows a function address or the type name,
	// not the closed-over map. A zero value holds no entries.
	// [Validate] inspects each value and refuses one that
	// contains '#', because an unquoted '#' is treated as a
	// comment by the Human-Optimized Config Object Notation
	// (HOCON) config consumer and would silently truncate the
	// credential. Error text names only a sanitized key,
	// never a secret value.
	Secrets Secrets

	// DARs are workspace-relative paths to Daml archive files
	// that must exist as regular files before a sandbox is
	// started, for example "lib/app.dar". Valid values: zero or
	// more relative paths inside the workspace root passed to
	// [Validate]. Each path is checked per segment. This
	// check is a pre-boot early warning: Validate looks, then
	// closes its handle, so a swap before any later open of the
	// same path is not covered. [ReadDARs] is the authority at
	// use: it repeats the walk and then opens and checks the
	// file under one handle, and returns the bytes. A caller
	// that runs a scenario should call ReadDARs and pass the
	// bytes on with [Document.ToRunnerWithDARs], not the path.
	// [Validate] refuses a list longer than [runmodel.MaxDARCount]
	// before it opens any path. [ReadDARs] applies the same
	// count cap and also refuses a set whose combined size
	// would exceed [runmodel.MaxDARAggregateBytes]. This walk
	// also refuses a "." segment, a backslash on every
	// platform, and a segment that starts with "-". It exists so
	// missing or unusable archives are reported before boot.
	DARs []string

	// Steps is the create-or-exercise sequence. Valid values:
	// one or more steps whose ids are unique and legal.
	// [Validate] rejects a document with no steps. It exists
	// so [Validate] can check ids and references, and so
	// [Document.ToRunner] can copy the runner-stable fields.
	Steps []Step

	// Invariants are the document-wide rules of the top-level
	// `invariants` list, in file order, for example "party
	// Charlie never sees Iou:Iou". Valid values: nil (none), or
	// entries that pass [Validate] (see [Invariant]). The loader
	// stores them and nothing evaluates them yet.
	// [Document.ToRunner] does not copy them.
	Invariants []Invariant
}

// Secrets holds named secret values behind a closure so that
// formatting a Document, a *Document, or a struct that contains
// one never prints a secret value or key. The holder has no
// Format or String method and contains only a func field, so a
// raw-field dump (including %p, %T, %w on a non-error, and a
// bad verb, which do not call Formatter or Stringer) shows a
// function address or the type name, not the closed-over map.
// A zero value holds no entries.
type Secrets struct {
	// each calls fn once for every key and value, in sorted
	// key order. It is nil when no secrets were provided.
	each func(fn func(key, value string))
}

// NewSecrets copies m into a closure and returns a Secrets
// holder. The copy is independent of later changes to m.
//
// m is the caller-supplied key and value map. A nil or empty
// map produces the zero [Secrets] value.
//
// The result is the holder stored on [Document.Secrets].
func NewSecrets(m map[string]string) Secrets {
	if len(m) == 0 {
		return Secrets{}
	}
	// held is a private copy of m so later edits to the
	// caller's map cannot change what Validate sees.
	held := maps.Clone(m)
	return Secrets{each: func(fn func(key, value string)) {
		// The range index is discarded because only the
		// sorted key is needed to look up the value.
		// k is one secret name, in sorted order so two
		// bad values report a stable first key.
		for _, k := range slices.Sorted(maps.Keys(held)) {
			fn(k, held[k])
		}
	}}
}

// Len returns the number of secret entries in s without exposing any key
// or value. The read-only MCP tool cdx_validate_scenario (M4 slice S3)
// reports this count as summary.secretsCount; secrets are counted, never
// printed (design note docs/design/m4-mcp-readonly.md section 3.5).
//
// s is the holder from [NewSecrets]; the zero value has no entries.
//
// The result is zero or positive.
func (s Secrets) Len() int {
	if s.each == nil {
		return 0
	}
	n := 0
	s.each(func(string, string) { n++ })
	return n
}

// Step is one create or one exercise in a [Document]. It carries
// the fields the runner already understands, plus an optional
// User that [Document.ToRunner] does not copy (the runner type has
// no matching field yet).
type Step struct {
	// ID is the step identifier, unique within the document and
	// a legal selector step id (it must start with a letter and
	// stay within the selector length and character rules), for
	// example "createNote". It is the JUnit case name once the
	// runner runs. [Validate] rejects an empty, illegal, or
	// repeated id before boot.
	ID string

	// ActAs is the list of scenario party names this step acts
	// as, for example ["Alice"]. Each name must appear in
	// [Document.Parties]. Valid values: one or more names.
	// [Validate] rejects an empty list. It exists so
	// [Validate] can reject a missing ActAs or a party the
	// document never declared. Party aliases stay in ActAs,
	// not in [Step.User].
	ActAs []string

	// User is an optional bare user id this step should run
	// as, for example "Alice". It is not a party alias or an
	// object; party aliases stay in [Step.ActAs]. Valid
	// values: empty, meaning no user is named, or a legal
	// Ledger API user id that appears in [Document.Users].
	// A legal id is 1 to 128 characters, each an ASCII letter
	// or digit or one of @ ^ $ . ! ` - # + ' ~ _ | : ( ), and
	// is not "." or "..". It is not copied by
	// [Document.ToRunner]. It exists so [Validate] can reject
	// an illegal id or a user that was never declared.
	User string

	// Create, if set, is the template create for this step. It
	// is mutually exclusive with [Step.Exercise]: [Validate]
	// requires exactly one of Create or Exercise. It may be
	// nil when Exercise is set. It exists so
	// [Document.ToRunner] can pass the create through
	// unchanged.
	Create *runmodel.Create

	// Exercise, if set, is the choice exercise for this step.
	// It is mutually exclusive with [Step.Create]: [Validate]
	// requires exactly one of Create or Exercise. It may be
	// nil when Create is set. It exists so [Document.ToRunner]
	// can pass the exercise through unchanged.
	Exercise *runmodel.Exercise

	// Disclose, if set, lists the created-contract selectors
	// ($step.created[Template]) whose contracts this exercise step
	// has explicitly disclosed to it, in file order. It is valid
	// only on an exercise step, and each selector must name an
	// earlier step. [Document.ToRunner] copies it to
	// runmodel.Step.Disclose. It is scenario input only and never
	// appears in the report. Nil means no disclosure.
	Disclose []string

	// Expect holds the step's assertions (the `expect` block):
	// visible, not_visible, authorizers, or fails. Valid values:
	// nil (no assertions, which every M1 scenario uses), or a
	// block that passes [Validate] (see [Expect]). It is scenario
	// input only: [Document.ToRunner] does not copy it, the runner
	// does not evaluate it, and cdx test refuses a document that
	// holds one (see [Document.HasAssertions]).
	Expect *Expect

	// Fails is the per-step expected-failure flag. [Document.ToRunner]
	// copies it to runmodel.Step.Fails. The loader does not evaluate it
	// and never sets it: a `fails` assertion is stored in
	// [Step.Expect], not here. False is the zero value.
	Fails bool
}

// ToRunner copies the fields the in-memory runner type already
// supports: Name, Parties, and the id, ActAs, Create, Exercise,
// Disclose, and Fails of each step. It does not copy Version, Users,
// Secrets, DARs, or Step.User; those stay on [Document] until
// the runner type grows matching fields. The Document method that
// sets DARData is [Document.ToRunnerWithDARs]; a caller may also
// set it on runmodel.Scenario directly. The Create and Exercise
// pointers are shared
// with d, so the caller must not mutate them between validation
// and the run. The Parties slice and each step's ActAs slice
// are also shared with d, like the Create and Exercise pointers.
//
// d is the document whose runner-stable fields are copied. It
// may be a zero value.
//
// The result is a new runmodel.Scenario, including when d is
// empty (Name and the slices are then zero values).
func (d Document) ToRunner() runmodel.Scenario {
	// steps is the runner-facing copy of d.Steps, same length
	// and order, without the User field. Unit: one runmodel.Step
	// per document step. It exists so the returned scenario
	// does not alias d.Steps if the caller later appends to it.
	steps := make([]runmodel.Step, len(d.Steps))
	for i := range d.Steps {
		// i is the index into d.Steps and steps, from 0 to
		// len(d.Steps)-1, used to write the copied step in
		// the same position.
		//
		// st is the document step being copied. Its Create
		// and Exercise pointers are reused, not deep-copied,
		// so the caller must not mutate them between
		// validation and the run.
		st := d.Steps[i]
		steps[i] = runmodel.Step{ID: st.ID, ActAs: st.ActAs, Create: st.Create, Exercise: st.Exercise, Disclose: st.Disclose, Fails: st.Fails}
	}
	var participants []runmodel.Participant
	if len(d.Participants) > 0 {
		participants = make([]runmodel.Participant, len(d.Participants))
		copy(participants, d.Participants)
	}
	return runmodel.Scenario{Name: d.Name, Participants: participants, Parties: d.Parties, Steps: steps}
}

// ToRunnerWithDARs is [Document.ToRunner] plus the DAR bytes that
// [ReadDARs] returned, placed on runmodel.Scenario.DARData in order.
// It copies no DAR path: the runner is given bytes, so it has no
// path to open again. [Document.ToRunner] itself still copies no
// DARs, so a caller that wants the DARs uploaded must use this
// method. dars must be the output of [ReadDARs] on the same
// document; a wrong slice is a caller bug. This method does not
// check length or paths, does not return an error, and does not
// panic. The byte slices are shared with dars, like the Create
// and Exercise pointers.
//
// dars is the result of [ReadDARs] for d; it may be empty.
//
// The result is a new runmodel.Scenario whose DARData has one entry
// per element of dars, or is nil when dars is empty.
func (d Document) ToRunnerWithDARs(dars []DAR) runmodel.Scenario {
	sc := d.ToRunner()
	// data is each DAR's bytes, in dars order.
	for _, dar := range dars {
		sc.DARData = append(sc.DARData, dar.Data)
	}
	return sc
}

// Sentinel errors returned by [Validate], [LoadFile],
// [LoadReader], and [ReadCapped]. Callers should test them
// with [errors.Is] or, for the structured [Error] value, with
// [errors.As]. None of these sentinels include a secret value
// or unsanitized path in their text.
var (
	// ErrDuplicateStep is returned by [Validate] when two steps
	// share the same id. The caller should fix the document so
	// each step id is unique before retrying.
	ErrDuplicateStep = errors.New("scenario: duplicate step id")

	// ErrInvalidStep is returned by [Validate] when a step id
	// is empty or is not a legal selector step id. The caller
	// should pick a unique id that starts with a letter and
	// follows the selector character rules.
	ErrInvalidStep = errors.New("scenario: invalid step id")

	// ErrUnknownParty is returned by [Validate] when a step
	// acts as a party that is not in [Document.Parties]. The
	// caller should declare the party or correct the ActAs
	// name.
	ErrUnknownParty = errors.New("scenario: unknown party")

	// ErrEmptyParty is returned by [Validate] when a declared
	// party name is empty. The caller should remove the empty
	// entry or replace it with a real name.
	ErrEmptyParty = errors.New("scenario: empty party name")

	// ErrDuplicateParty is returned by [Validate] when two
	// declared party names are the same. The caller should
	// make each party name unique.
	ErrDuplicateParty = errors.New("scenario: duplicate party name")

	// ErrUnknownUser is returned by [Validate] when a step's
	// User is non-empty and is not in [Document.Users]. The
	// caller should declare the user or clear the field.
	ErrUnknownUser = errors.New("scenario: unknown user")

	// ErrInvalidUser is returned by [Validate] when a step's
	// User is non-empty and is not a legal Ledger API user id
	// (see [Step.User]). The caller should correct the id.
	ErrInvalidUser = errors.New("scenario: invalid user id")

	// ErrNoSteps is returned by [Validate] when the document
	// has no steps. The caller should add at least one step.
	ErrNoSteps = errors.New("scenario: at least one step is required")

	// ErrEmptyActAs is returned by [Validate] when a step has
	// no ActAs party. The caller should name at least one
	// declared party on that step.
	ErrEmptyActAs = errors.New("scenario: step has no ActAs party")

	// ErrStepAction is returned by [Validate] when a step has
	// neither Create nor Exercise, or has both. This check
	// duplicates the runner's run-time check in
	// runner.checkScenario, so a bad step fails before boot
	// with the same rule the runner would apply later. The
	// caller should set exactly one of Create or Exercise.
	ErrStepAction = errors.New("scenario: step must have exactly one of create or exercise")

	// ErrMissingDAR is returned by [Validate] and [ReadDARs] when
	// a DAR path does not exist inside the workspace root. The caller
	// should place the archive at that relative path or correct
	// the path.
	ErrMissingDAR = errors.New("scenario: DAR path does not exist")

	// ErrInvalidDAR is returned by [Validate] and [ReadDARs] when
	// a DAR path is empty, has an empty segment, is absolute or has a
	// volume name, contains a NUL byte or a backslash, has a
	// segment that is ".", ".." or starts with "-", has a
	// symlink or a non-directory at an intermediate segment,
	// or has a leaf that is not a regular file (including a
	// leaf symlink). [ReadDARs] also returns it when the leaf
	// was replaced after the walk (another file, a symlink, a
	// directory, or a FIFO), is empty, or cannot be opened,
	// statted, or read. The caller should supply a non-empty
	// regular file inside the workspace, using only relative
	// slash-separated segments, and keep the workspace stable
	// while the run starts.
	ErrInvalidDAR = errors.New("scenario: DAR path is not a usable file")

	// ErrTooManyDARs is returned by [Validate] and [ReadDARs]
	// when a document lists more than [runmodel.MaxDARCount] DAR
	// paths. The count is checked before any path is opened,
	// including before the workspace-root check, so a too-long
	// list is refused even when no workspace is supplied. The
	// error detail carries the observed count and the cap, and
	// never a path or archive bytes. The caller should list at
	// most MaxDARCount archives.
	ErrTooManyDARs = errors.New("scenario: too many DAR paths")

	// ErrDARAggregateTooLarge is returned by [ReadDARs] when the
	// running total of archive bytes would exceed
	// [runmodel.MaxDARAggregateBytes]. The check happens before
	// the file that would cross the cap is read, using the
	// opened handle's size, and again after the read in case
	// that size was stale. No partial result is returned. The
	// error detail names the path that would have crossed the
	// cap, passed through [safeio.DisplayPath], and never
	// includes archive bytes. The caller should reduce the set
	// of archives.
	ErrDARAggregateTooLarge = errors.New("scenario: DAR aggregate size exceeds the cap")

	// ErrSecretHash is returned by [Validate] when a parsed
	// secret string contains a '#' character. An unquoted '#'
	// is treated as a comment by the Human-Optimized Config
	// Object Notation (HOCON) config consumer, so a '#' would
	// silently truncate the credential. The caller should
	// replace the secret with a value that does not contain
	// '#'. The error text never includes the secret itself.
	ErrSecretHash = errors.New("scenario: secret contains '#'")

	// ErrNoWorkspace is returned by [Validate] and [ReadDARs] when
	// the document lists at least one DAR path but workspaceRoot is empty.
	// The caller should pass the workspace directory that
	// confines those paths.
	ErrNoWorkspace = errors.New("scenario: workspace root is required to check DAR paths")

	// ErrNilLoader is returned by [LoadFile] and [LoadReader]
	// when the Loader is nil. The caller should pass a concrete
	// parser (or a test fake).
	ErrNilLoader = errors.New("scenario: loader is required")

	// ErrNilReader is returned by [ReadCapped] and [LoadReader]
	// when the reader is nil. The caller should pass a readable
	// source of scenario bytes.
	ErrNilReader = errors.New("scenario: reader is required")

	// ErrNilDocument is returned by [LoadFile] and [LoadReader]
	// when the loader returns a nil document and a nil error.
	// The caller should use a loader that returns a non-nil
	// [Document] on success, as required by [Loader].
	ErrNilDocument = errors.New("scenario: loader returned no document")
)

// Error is a structured validation failure. It wraps a sentinel
// from the block above and may carry a secret-free detail such as
// a sanitized step id or path.
type Error struct {
	// Err is the classifying sentinel, for example
	// [ErrInvalidDAR]. It is never a secret value. It exists
	// so callers can use [errors.Is] without parsing the
	// message.
	Err error

	// Detail is a sanitized, secret-free description of what
	// failed, such as a step id, a party name, or a relative
	// DAR path. Format: text already passed through
	// [safeio.DisplayPath], so a newline or tab cannot split a
	// log line. It is empty only when no extra context
	// is safe to include. It must never contain a secret value.
	// It exists so logs can name the offending field without
	// leaking credentials or control sequences.
	Detail string
}

// Error returns the sentinel text, followed by ": " and Detail when
// Detail is non-empty. A nil receiver yields a fixed fallback so a
// nil *Error does not panic if formatted.
//
// e is the validation error being formatted. It may be nil.
//
// The result is the sentinel text, optionally followed by the
// secret-free detail, or the fixed fallback when e is nil.
func (e *Error) Error() string {
	if e == nil || e.Err == nil {
		return "scenario: validation error"
	}
	if e.Detail == "" {
		return e.Err.Error()
	}
	return e.Err.Error() + ": " + e.Detail
}

// Unwrap returns the classifying sentinel so [errors.Is] and
// [errors.As] work.
//
// e is the validation error whose sentinel is requested. It
// may be nil.
//
// The result is the sentinel in e.Err, or nil when e is nil
// or e.Err is nil.
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// Loader turns already-capped scenario bytes into a [Document].
// The parse call sits behind this interface so tests can use a
// fake and [YAMLLoader] plugs in without changing the load path.
// Implementations must not read from the original file or reader;
// they receive only the buffer the caller already capped.
type Loader interface {
	// Parse decodes data into a [Document].
	//
	// data is the already-capped buffer, at most
	// [MaxScenarioBytes] long, never a live reader.
	//
	// The result is the parsed document on success. It is nil
	// when the error result is non-nil, and must be non-nil
	// when the error result is nil.
	//
	// The error result is nil on success, or explains why the
	// bytes could not be parsed. Implementations must not echo
	// input bytes or secret values in the error. [YAMLLoader]
	// is the YAML implementation in this package.
	Parse(data []byte) (*Document, error)
}

// ReadCapped copies r into a buffer of at most [MaxScenarioBytes]
// bytes. It reads at most MaxScenarioBytes+1 bytes with a limited
// reader and, if that many bytes arrived, returns [safeio.ErrTooLarge]
// without handing anything to a parser. The cap is therefore
// enforced before any parse. Callers should test the too-large
// case with [errors.Is].
//
// r is the source of scenario bytes, for example a test buffer
// or standard input. It must be non-nil; a nil r returns
// [ErrNilReader]. ReadCapped relies on [io.ReadAll] and
// trusts r to follow the [io.Reader] contract. A reader that
// reports an out-of-range n can panic or corrupt the data,
// and one that returns (0, nil) forever blocks. The caller
// owns deadlines and cancellation.
//
// The result is the exact bytes read, with length at most
// MaxScenarioBytes, or nil on error. A short or empty input
// is allowed.
//
// The error result is nil on success, [ErrNilReader] when r
// is nil, a reader error, or a value that wraps
// [safeio.ErrTooLarge] when the input exceeds the cap. A
// reader error is returned unchanged, so its text can carry
// caller-supplied text such as a path or control bytes, for
// example a closed *os.File's PathError. Callers must pass
// its text through sanitize.String before printing it.
func ReadCapped(r io.Reader) ([]byte, error) {
	if r == nil {
		return nil, ErrNilReader
	}
	// data is the bounded copy of r: at most MaxScenarioBytes+1
	// bytes, so an oversized source is detected without reading
	// the rest of it. Unit: bytes. readErr records a failure
	// from the underlying reader, not the cap itself.
	data, readErr := io.ReadAll(io.LimitReader(r, MaxScenarioBytes+1))
	if readErr != nil {
		return nil, readErr
	}
	if int64(len(data)) > MaxScenarioBytes {
		return nil, fmt.Errorf("scenario: input too large: %w", safeio.ErrTooLarge)
	}
	return data, nil
}

// LoadFile reads relPath inside rootDir with [safeio.ReadFile] at
// a cap of [MaxScenarioBytes], then asks loader to parse the
// buffer. The parser never sees a live file handle. Path
// confinement is enforced by that ReadFile call, which applies
// safeio's own path rules; those failures wrap
// [safeio.ErrRefused]. An oversized file wraps [safeio.ErrTooLarge].
// Callers should test both with [errors.Is].
// Fail closed: unrecognized or unverifiable input takes the
// safe failure. A nil loader, a refused path, an oversized
// file, or a nil document with a nil error from Parse
// ([ErrNilDocument]) is an error, and a nil loader is refused
// without reading.
//
// rootDir is the trusted workspace directory that confines the
// read, for example the process working directory. Format: a
// non-empty directory path. An empty rootDir wraps
// [safeio.ErrRefused]. The Lstat-to-open window is the one
// [safeio.ReadFile] documents: that walk and the later open
// are not atomic.
//
// relPath is the scenario file path relative to rootDir, for
// example "scenarios/demo.txt".
//
// loader is the parser for the already-capped bytes and must
// be non-nil; a nil loader returns [ErrNilLoader] without
// reading the file.
//
// The result is the document that loader.Parse returned, or
// nil when the error result is non-nil. The result is nil
// exactly when the error is non-nil.
//
// The error result is nil on success, [ErrNilLoader] when
// loader is nil (checked before any read), a value that wraps
// [safeio.ErrRefused] or [safeio.ErrTooLarge], an open or read
// failure from [safeio.ReadFile], the error returned by
// loader.Parse, or [ErrNilDocument] when Parse returns a nil
// document with a nil error. Errors from safeio.ReadFile have
// already passed path text through sanitize.String; an error
// from loader.Parse is the loader's own and must not echo
// input (see [Loader]).
func LoadFile(rootDir, relPath string, loader Loader) (*Document, error) {
	if loader == nil {
		return nil, ErrNilLoader
	}
	// data is the confined, size-capped file contents, at most
	// MaxScenarioBytes long. Unit: bytes. readErr wraps a
	// safeio refusal, a too-large input, or an open failure.
	data, readErr := safeio.ReadFile(rootDir, relPath, MaxScenarioBytes)
	if readErr != nil {
		return nil, readErr
	}
	return parseLoaded(loader, data)
}

// LoadReader copies r through [ReadCapped] and then asks loader to
// parse the buffer. The parser never receives r itself, so the
// cap is applied before any parse. An oversized input wraps
// [safeio.ErrTooLarge]; a nil r returns [ErrNilReader]; a nil
// loader returns [ErrNilLoader] after the cap check so an
// oversized nil-loader call still reports the size failure first.
// Fail closed: unrecognized or unverifiable input takes the
// safe failure. A nil reader, a nil loader, an oversized
// input, or a nil document with a nil error from Parse
// ([ErrNilDocument]) is an error.
//
// r is the source of scenario bytes and must be non-nil.
// It must follow the [io.Reader] contract described on
// [ReadCapped]. A reader that reports an out-of-range n
// can panic or corrupt the data, and one that returns
// (0, nil) forever blocks, as documented there. The
// caller owns deadlines and cancellation.
//
// loader is the parser for the already-capped buffer and must
// be non-nil once the cap has passed.
//
// The result is the document that loader.Parse returned, or
// nil when the error result is non-nil. The result is nil
// exactly when the error is non-nil.
//
// The error result is nil on success, [ErrNilReader] when r
// is nil, a reader error, a value that wraps
// [safeio.ErrTooLarge] when the input exceeds the cap,
// [ErrNilLoader] when loader is nil (checked after the cap),
// the error returned by loader.Parse, or [ErrNilDocument]
// when Parse returns a nil document with a nil error. A
// reader error is returned unchanged, so its text can carry
// caller-supplied text such as a path or control bytes, for
// example a closed *os.File's PathError. Callers must pass
// its text through sanitize.String before printing it.
func LoadReader(r io.Reader, loader Loader) (*Document, error) {
	// data is the size-capped copy of r, at most
	// MaxScenarioBytes long. Unit: bytes. capErr is a cap or
	// read failure; on success it is nil and data is safe to
	// parse.
	data, capErr := ReadCapped(r)
	if capErr != nil {
		return nil, capErr
	}
	if loader == nil {
		return nil, ErrNilLoader
	}
	return parseLoaded(loader, data)
}

// parseLoaded asks loader to parse data and refuses a nil
// document with a nil error. The result is nil exactly when
// the error is non-nil.
//
// loader is the parser that already passed the nil-loader
// check, for example the Loader passed to [LoadFile] or
// [LoadReader]. It must be non-nil.
//
// data is the already-capped buffer, at most
// [MaxScenarioBytes] long, never a live reader.
//
// The result is the document that loader.Parse returned, or
// nil when the error result is non-nil. The result is nil
// exactly when the error is non-nil.
//
// The error result is nil when Parse returns a non-nil
// document and a nil error, the error Parse returned
// (unchanged), or [ErrNilDocument] when Parse returns a
// nil document with a nil error.
func parseLoaded(loader Loader, data []byte) (*Document, error) {
	// doc and err are the loader's raw result. A non-nil
	// error is returned with a nil document so the result
	// is nil exactly when the error is non-nil. A nil
	// document with a nil error is replaced with
	// [ErrNilDocument].
	doc, err := loader.Parse(data)
	if err != nil {
		return nil, err
	}
	if doc == nil {
		return nil, ErrNilDocument
	}
	return doc, nil
}

// Validate checks doc before a sandbox is started. It requires
// at least one step, a unique legal id, and exactly one of
// Create or Exercise on every step, that declared party names
// are non-empty and unique, a non-empty ActAs on every step,
// that every ActAs party is declared on the document, that a
// non-empty [Step.User] is a legal Ledger API user id and is
// declared in Users, that every typed selector names an
// earlier step (no dangling reference, [ErrDanglingRef]), that
// no parsed secret string contains a
// '#' character, that the document lists at most
// [runmodel.MaxDARCount] DAR paths, and that every DAR path
// exists as a regular file inside workspaceRoot. It returns
// nil when those checks pass.
// Fail closed: unrecognized or unverifiable input takes the
// safe failure. A missing step or ActAs, a step that is not
// exactly one of create or exercise, an empty or duplicate
// declared party name, a declared-name miss, an illegal user
// id, a selector naming a step that is missing, the step
// itself, or a later step, a malformed assertion (an expect block or
// an invariant that breaks a rule of expect.go: [ErrInvalidAssertion],
// or a party it names that is not declared: [ErrUnknownParty]), a '#'
// in a secret, too many DAR paths, or an unusable DAR path is an
// error. Assertions are only checked for form; nothing here evaluates
// them.
//
// DAR path checks are a pre-boot early warning, not a guarantee
// about a later open. Validate looks (Lstat, then the root is
// closed), so a swap between this look and any later open of the
// same path is not covered, and a later safeio.ReadFile call
// applies that package's own path rules, which are not the same
// set. Callers that need the bytes run [ReadDARs] after Validate:
// it opens under one handle, checks the opened file, and returns
// the bytes, so nothing downstream opens the path again. This
// walk also refuses a "." segment, a backslash on every
// platform, and a segment that starts with "-".
//
// doc is the in-memory document to check. A document with no
// steps is rejected ([ErrNoSteps]), including the zero value.
//
// workspaceRoot is the trusted workspace directory that confines
// DAR path checks, for example the process working directory.
// Format: a directory path. It may be empty when doc.DARs is empty.
// When doc.DARs is longer than [runmodel.MaxDARCount], the result is
// [ErrTooManyDARs] even if workspaceRoot is empty. When doc.DARs
// is non-empty and within the cap, a missing workspaceRoot
// returns [ErrNoWorkspace].
//
// The error result is nil when the checks pass. A list longer
// than [runmodel.MaxDARCount] wraps [ErrTooManyDARs]. Path failures
// wrap [ErrMissingDAR] or [ErrInvalidDAR]; callers should test
// them with [errors.Is]. A workspace root that cannot be
// opened is returned as a wrapped open error, not those
// sentinels. The root path and any path-bearing os error in
// that wrap are passed through [safeio.DisplayPath] and
// [safeio.CleanFSErr].
func Validate(doc Document, workspaceRoot string) error {
	// checks are the in-memory pre-boot checks, in order:
	// steps (at least one, unique legal ids, exactly one of
	// create or exercise), declared parties (non-empty and
	// unique), ActAs (non-empty and declared), User (legal
	// id and declared), typed selectors naming only earlier
	// steps (checkStepRefs, refs.go; the E3-X03 dangling
	// reference rule of issue #201), then '#'-free secrets.
	// The first error stops the walk. DAR paths are checked
	// after, because they take a workspace root.
	for _, fn := range []func(Document) error{checkSteps, checkPartyRefs, checkParticipants, checkUserRefs, checkStepRefs, checkInterfaceExercises, checkAssertions, checkSecrets} {
		// err is why that check failed. A nil value means
		// it passed.
		if err := fn(doc); err != nil {
			return err
		}
	}
	return checkDARs(doc, workspaceRoot)
}

// checkSteps reports a document with no steps, the first illegal
// or duplicate step id in doc, or the first step that does not
// have exactly one of Create or Exercise. The action check
// duplicates the runner's run-time check in runner.checkScenario.
//
// doc is the document whose steps are checked.
//
// The error result is nil when there is at least one step, every
// step id is unique and legal, and every step has exactly one of
// Create or Exercise, or a value that wraps [ErrNoSteps],
// [ErrInvalidStep], [ErrDuplicateStep], or [ErrStepAction].
func checkSteps(doc Document) error {
	if len(doc.Steps) == 0 {
		return &Error{Err: ErrNoSteps}
	}
	// seen records ids already accepted, keyed by the exact
	// id string, so a later repeat can be detected.
	seen := make(map[string]struct{}, len(doc.Steps))
	for i := range doc.Steps {
		// i is the index of the step under check, from 0
		// to len(doc.Steps)-1.
		//
		// id is that step's identifier, for example
		// "createNote". It must be a legal selector step
		// id and unique in seen.
		id := doc.Steps[i].ID
		if !selector.ValidStep(id) {
			return &Error{Err: ErrInvalidStep, Detail: safeio.DisplayPath(id)}
		}
		// already is true when id was recorded earlier in
		// seen, which means this is a duplicate; the first
		// occurrence is the one that stays in the map. The
		// map value is discarded because only presence matters.
		if _, already := seen[id]; already {
			return &Error{Err: ErrDuplicateStep, Detail: safeio.DisplayPath(id)}
		}
		seen[id] = struct{}{}
		// Neither Create nor Exercise, or both, fails closed,
		// matching runner.checkScenario.
		if (doc.Steps[i].Create == nil) == (doc.Steps[i].Exercise == nil) {
			return &Error{Err: ErrStepAction, Detail: safeio.DisplayPath(id)}
		}
		// Disclose is for an exercise step only.
		if doc.Steps[i].Create != nil && len(doc.Steps[i].Disclose) > 0 {
			return &Error{Err: ErrStepAction, Detail: safeio.DisplayPath(id + ": disclose is allowed only on an exercise step")}
		}
	}
	return nil
}

// checkPartyRefs reports the first empty or duplicate declared
// party name, the first empty ActAs list, or the first ActAs
// name that is not in doc.Parties.
//
// doc is the document being checked.
//
// The error result is nil when every declared party name is
// non-empty and unique, every step has a non-empty ActAs, and
// every ActAs name is declared, or a value that wraps
// [ErrEmptyParty], [ErrDuplicateParty], [ErrEmptyActAs], or
// [ErrUnknownParty].
func checkPartyRefs(doc Document) error {
	// declared is the set of party names from doc.Parties, keyed
	// by the exact name, so a step reference can be looked up
	// in constant time. An empty or repeated name fails before
	// it is recorded.
	declared := make(map[string]struct{}, len(doc.Parties))
	// The range index is discarded because only the declared
	// party name is inspected.
	for _, name := range doc.Parties {
		// name is one declared party, for example "Alice".
		// Empty and duplicate names fail closed so a later
		// ActAs check cannot treat them as a valid declaration.
		if name == "" {
			return &Error{Err: ErrEmptyParty}
		}
		// already is true when name was recorded earlier in
		// declared, which means the declared party name is
		// repeated. The map value is discarded because only
		// presence matters.
		if _, already := declared[name]; already {
			return &Error{Err: ErrDuplicateParty, Detail: safeio.DisplayPath(name)}
		}
		declared[name] = struct{}{}
	}
	for i := range doc.Steps {
		// i is the index of the step whose ActAs list is
		// being checked, from 0 to len(doc.Steps)-1.
		if len(doc.Steps[i].ActAs) == 0 {
			return &Error{Err: ErrEmptyActAs, Detail: safeio.DisplayPath(doc.Steps[i].ID)}
		}
		// The range index is discarded because only the
		// ActAs party name is checked.
		for _, party := range doc.Steps[i].ActAs {
			// party is one ActAs name on this step, for
			// example "Alice". It must be present in
			// declared; unknown names fail closed.
			// declaredParty is true when party appears in
			// doc.Parties. A missing name fails closed. The
			// map value is discarded because only presence
			// matters.
			if _, declaredParty := declared[party]; !declaredParty {
				return &Error{Err: ErrUnknownParty, Detail: safeio.DisplayPath(party)}
			}
		}
	}
	return nil
}

// userIDRe is the Ledger API user identifier rule from the
// Canton 3.7.4 JSON Ledger API OpenAPI ("User.id"): 1 to 128
// characters, each an ASCII letter or digit or one of
// @ ^ $ . ! ` - # + ' ~ _ | : ( ). Example: "observer-alice".
// The set has no space or control character. The two dot
// segments "." and ".." also match the character set but are
// refused. This package keeps its own copy of the rule so a
// bad Step.User fails pre-boot. Issue #61 is adding a shared
// validator in internal/ledger; that work is not on main yet,
// so this package cannot call it. A follow-up will switch to
// the shared helper once it lands.
var userIDRe = regexp.MustCompile("^[A-Za-z0-9@^$.!`#+'~_|:()-]{1,128}$")

// checkUserRefs reports the first non-empty Step.User that is
// not a legal Ledger API user id, or that is not in doc.Users.
//
// doc is the document being checked.
//
// The error result is nil when every named user is a legal id
// and is declared, including when User is left empty on every
// step, or a value that wraps [ErrInvalidUser] or
// [ErrUnknownUser].
func checkUserRefs(doc Document) error {
	// declared is the set of user identifiers from doc.Users,
	// keyed by the exact identifier, so a step's User can be
	// looked up quickly. Duplicate declarations collapse to
	// one entry.
	declared := make(map[string]struct{}, len(doc.Users))
	// The range index is discarded because only the declared
	// user identifier is recorded.
	for _, name := range doc.Users {
		// name is one declared user identifier, for example
		// "Alice". Empty entries are recorded as-is.
		declared[name] = struct{}{}
	}
	for i := range doc.Steps {
		// i is the index of the step whose User is being
		// checked, from 0 to len(doc.Steps)-1.
		// user is that step's optional user identifier.
		// Empty means this step names no user and is skipped.
		user := doc.Steps[i].User
		if user == "" {
			continue
		}
		// A non-empty User must be a legal Ledger API user
		// id before the declared-name check. Illegal ids
		// fail closed even when they also happen to appear
		// in doc.Users.
		if !userIDRe.MatchString(user) || user == "." || user == ".." {
			return &Error{Err: ErrInvalidUser, Detail: safeio.DisplayPath(user)}
		}
		// declaredUser is true when user appears in
		// doc.Users. A missing name fails closed. The map
		// value is discarded because only presence matters.
		if _, declaredUser := declared[user]; !declaredUser {
			return &Error{Err: ErrUnknownUser, Detail: safeio.DisplayPath(user)}
		}
	}
	return nil
}

// checkSecrets reports the first secret value that contains a '#'.
// An unquoted '#' is treated as a comment by the Human-Optimized
// Config Object Notation (HOCON) config consumer, so a '#' would
// silently truncate the credential.
//
// doc is the document whose [Document.Secrets] holder is walked.
//
// The error result is nil when every value is free of '#', or a
// value that wraps [ErrSecretHash] and names only the sanitized
// key.
func checkSecrets(doc Document) error {
	if doc.Secrets.each == nil {
		return nil
	}
	// found is the first '#' failure, or nil if every value
	// is clean. It is set inside each because the callback
	// cannot return an error directly.
	var found error
	doc.Secrets.each(func(key, value string) {
		if found != nil {
			return
		}
		// key is the secret name, for example "tok". value
		// is the secret string; it is inspected and never
		// copied into the error.
		if strings.Contains(value, "#") {
			found = &Error{Err: ErrSecretHash, Detail: safeio.DisplayPath(key)}
		}
	})
	return found
}

// darCountDetail is the [Error].Detail for [ErrTooManyDARs]. It
// carries the observed path count and the cap, and nothing else:
// no path, and no archive bytes.
//
// n is the number of DAR paths in the document. Unit: count of
// paths. It is the value that exceeded [runmodel.MaxDARCount].
//
// The result is a short decimal phrase such as "17, cap 16".
func darCountDetail(n int) string {
	return fmt.Sprintf("%d, cap %d", n, runmodel.MaxDARCount)
}

// checkDARs reports the first DAR path that is missing or not a
// usable regular file inside workspaceRoot. The walk is a
// pre-boot early warning: the root is closed after the last
// Lstat, so a swap before a later open is not covered here. That
// open is covered by [ReadDARs], which walks again and checks the
// opened file. This walk also refuses a "." segment, a backslash
// on every platform, and a segment that starts with "-".
//
// doc is the document whose DARs list is checked.
//
// workspaceRoot is the trusted workspace directory. It may be
// empty only when doc.DARs is empty.
//
// The error result is nil when every path is a regular file, or
// a value that wraps [ErrTooManyDARs], [ErrNoWorkspace],
// [ErrMissingDAR], or [ErrInvalidDAR], or a wrapped open error
// when the root cannot be opened. A wrapped open error passes
// the root path and any path-bearing os error through
// [safeio.DisplayPath] and [safeio.CleanFSErr].
func checkDARs(doc Document, workspaceRoot string) error {
	if len(doc.DARs) == 0 {
		return nil
	}
	// The count cap is checked before the workspace is opened
	// so a too-long list cannot force a walk, and so it wins
	// over [ErrNoWorkspace].
	if len(doc.DARs) > runmodel.MaxDARCount {
		return &Error{Err: ErrTooManyDARs, Detail: darCountDetail(len(doc.DARs))}
	}
	if workspaceRoot == "" {
		return ErrNoWorkspace
	}
	// root is the confined workspace handle used for Lstat.
	// openErr records why workspaceRoot could not be opened,
	// for example because it is not a directory.
	root, openErr := openWorkspace(workspaceRoot)
	if openErr != nil {
		return openErr
	}
	// Close the root after the last Lstat. The close error is
	// discarded because the handle was opened only for
	// read-only lookups, and a close failure cannot change a
	// result that is already decided.
	defer func() { _ = root.Close() }()

	// The range index is discarded because only the relative
	// DAR path is checked.
	for _, rel := range doc.DARs {
		// rel is one workspace-relative DAR path, for
		// example "lib/app.dar". It is walked per segment
		// with Lstat so intermediate and leaf symlinks
		// are not followed.
		//
		// err is why this path is not a usable regular file
		// inside root. A nil value means the leaf exists
		// and is a regular file.
		if _, err := checkDAR(root, rel); err != nil {
			return err
		}
	}
	return nil
}

// openWorkspace opens workspaceRoot as a confined os.Root. It is
// shared by [Validate]'s walk and [ReadDARs] so both report an
// unopenable workspace the same way.
//
// workspaceRoot is the trusted workspace directory. It must be
// non-empty; callers check that first.
//
// The first result is the open handle, which the caller closes, or
// nil on error. The error result is a wrapped open error whose root
// path and os error pass through [safeio.DisplayPath] and
// [safeio.CleanFSErr], or nil.
func openWorkspace(workspaceRoot string) (*os.Root, error) {
	// root is the handle; openErr is why the open failed, for
	// example because workspaceRoot is not a directory.
	root, openErr := os.OpenRoot(workspaceRoot)
	if openErr != nil {
		return nil, fmt.Errorf("scenario: open workspace root %q: %w", safeio.DisplayPath(workspaceRoot), safeio.CleanFSErr(openErr))
	}
	return root, nil
}

// checkDAR reports whether rel exists as a regular file inside
// root. It walks each path segment with root.Lstat, like
// safeio's segment walk, because safeio does not export a
// segment validator. On its own this check is a pre-boot early
// warning: it covers nothing after the Lstat. [ReadDARs] calls it
// to get the leaf's Lstat result and then compares that with the
// handle it opens, which is what covers the later open. This walk
// also refuses a "." segment, a backslash on every platform, and
// a segment that starts with "-".
//
// root is an already-open workspace root and must be non-nil.
//
// rel is the workspace-relative DAR path to inspect.
//
// The first result is the Lstat result of the leaf when the leaf
// is a regular file, and nil on error.
//
// The error result is nil when the leaf is a regular file. It
// wraps [ErrMissingDAR] when a segment does not exist and
// [ErrInvalidDAR] when the path is empty, has an empty segment,
// is absolute or has a volume name, contains a NUL byte or a
// backslash, has a segment that is ".", ".." or starts with
// "-", has a symlink or a non-directory in the middle, or has
// a leaf that is not a regular file. Callers should test those
// sentinels with [errors.Is]. Detail is always passed through
// [safeio.DisplayPath].
func checkDAR(root *os.Root, rel string) (os.FileInfo, error) {
	if rel == "" || strings.ContainsRune(rel, 0) || strings.Contains(rel, `\`) || filepath.IsAbs(rel) || filepath.VolumeName(rel) != "" || strings.HasPrefix(rel, "/") {
		return nil, &Error{Err: ErrInvalidDAR, Detail: safeio.DisplayPath(rel)}
	}
	// raw is rel split on '/', so each element can be checked
	// before any Lstat. Backslashes were already refused, so
	// a Windows separator cannot hide inside a Linux name.
	raw := strings.Split(rel, "/")
	// segs are the non-empty path components to walk, in order.
	segs := make([]string, 0, len(raw))
	// The range index is discarded because only the segment
	// text is inspected.
	for _, seg := range raw {
		// seg is one path component, for example "lib" or
		// "app.dar". Empty, ".", "..", and leading '-' are
		// refused so flag-shaped or traversing names never
		// reach Lstat.
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, "-") {
			return nil, &Error{Err: ErrInvalidDAR, Detail: safeio.DisplayPath(rel)}
		}
		segs = append(segs, seg)
	}
	// leaf is the Lstat result of the final segment, set on the
	// last iteration. [ReadDARs] compares it with the opened
	// handle. It is nil only on error returns.
	var leaf os.FileInfo
	for i := range segs {
		// i is the zero-based index of the component under
		// check, from 0 to len(segs)-1.
		//
		// prefix is the relative path from root through
		// segs[i], for example "lib/app.dar".
		prefix := filepath.Join(segs[:i+1]...)
		// info describes prefix without following a symlink
		// at that last segment. statErr records why the
		// lookup failed, including os.ErrNotExist.
		info, statErr := root.Lstat(prefix)
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				return nil, &Error{Err: ErrMissingDAR, Detail: safeio.DisplayPath(rel)}
			}
			return nil, &Error{Err: ErrInvalidDAR, Detail: safeio.DisplayPath(rel)}
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, &Error{Err: ErrInvalidDAR, Detail: safeio.DisplayPath(rel)}
		}
		if i < len(segs)-1 {
			if !info.IsDir() {
				return nil, &Error{Err: ErrInvalidDAR, Detail: safeio.DisplayPath(rel)}
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return nil, &Error{Err: ErrInvalidDAR, Detail: safeio.DisplayPath(rel)}
		}
		leaf = info
	}
	return leaf, nil
}

// ErrInvalidInterface is returned when an exercise step's optional
// interface identifier is not a legal template reference (the
// templateRef grammar, at most 256 bytes).
var ErrInvalidInterface = errors.New("scenario: invalid interface identifier")
