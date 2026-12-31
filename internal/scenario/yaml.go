// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/spinnaker-wind/canton-dx/internal/runmodel"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/selector"
)

// maxYAMLDepth is the deepest a node may sit in a scenario, counted
// as the number of nodes on its path with the root mapping at depth
// 1; scalars and mapping keys count. Unit: nesting levels. A real
// scenario nests under 12 levels. Raising it lets hostile input
// recurse deeper; lowering it below about 20 would refuse deep but
// legitimate Daml record arguments.
const maxYAMLDepth = 64

// maxYAMLNodes is the most nodes (mappings, sequences, scalars, and
// mapping keys, not the document wrapper) one scenario may hold.
// Unit: nodes. It bounds the walk and the typed decode on a wide
// but shallow input; raising it lets one input cost more time and
// memory.
const maxYAMLNodes = 20000

// Walk contexts name where in the scenario schema a node sits, so the
// node pass knows which keys a mapping may hold and whether a null is
// allowed. Each value is a short ASCII word, never shown to users.
const (
	// ctxRoot is the top-level scenario mapping.
	ctxRoot = "root"
	// ctxSteps is the value of the root key "steps".
	ctxSteps = "steps"
	// ctxStep is one entry of the steps sequence.
	ctxStep = "step"
	// ctxCreate is the value of a step's "create" key. Its text is
	// also the key name, which childCtx relies on.
	ctxCreate = "create"
	// ctxExercise is the value of a step's "exercise" key. Its text
	// is also the key name, which childCtx relies on.
	ctxExercise = "exercise"
	// ctxArgs is anything at or below a create or exercise "args"
	// key: free-form Daml arguments, where nulls are allowed and
	// keys are not checked against the schema.
	ctxArgs = "args"
	// ctxValue is any other value position, such as a name or a
	// party list, where only scalars and sequences are expected.
	ctxValue = "value"
	// ctxExpect is the value of a step's "expect" key: the
	// assertion block, whose keys are checked against yamlKeys.
	ctxExpect = "expect"
	// ctxAuthorizers is the value of an expect block's
	// "authorizers" key. Its text is also the key name, which
	// childCtx relies on.
	ctxAuthorizers = "authorizers"
	// ctxFails is the value of an expect block's "fails" key. Its
	// text is also the key name, which childCtx relies on.
	ctxFails = "fails"
	// ctxInvariants is the value of the root key "invariants": a
	// sequence of rule mappings.
	ctxInvariants = "invariants"
	// ctxInvariant is one entry of the invariants sequence.
	ctxInvariant = "invariant"
	// ctxNever is the value of an invariant's "never" key.
	ctxNever = "never"
	// ctxParticipants is the value of the root key "participants": a
	// sequence of participant mappings.
	ctxParticipants = "participants"
	// ctxParticipant is one entry of the participants sequence.
	ctxParticipant = "participant"
)

// Sentinel errors from [YAMLLoader.Parse]. Each is wrapped in an
// [*Error] whose Detail is at most "line N" (the source line of the
// offending node), so test with [errors.Is] and [errors.As]. None
// carries input text. Every one means the scenario file is
// malformed; cdx test reports it as exit code 4 (InvalidInput).
// The caller should fix the scenario file.
var (
	// ErrEmptyScenario is returned when the input holds no YAML
	// document: it is empty, or only comments and blank lines.
	ErrEmptyScenario = errors.New("scenario: YAML input is empty")

	// ErrEncoding is returned when the input has a NUL byte, is
	// not valid UTF-8, or starts with a UTF-16 byte order mark.
	ErrEncoding = errors.New("scenario: YAML input is not NUL-free UTF-8 text")

	// ErrUnparsable is returned when the YAML syntax is invalid, or
	// when the parser panicked; the parser's own message is
	// dropped because it can quote input.
	ErrUnparsable = errors.New("scenario: YAML could not be parsed")

	// ErrUnknownField is returned for a mapping key the scenario
	// format does not define at that position, for example
	// "users", "secrets", a step's "user", or "actas".
	ErrUnknownField = errors.New("scenario: unknown YAML key")

	// ErrDuplicateKey is returned when a mapping repeats a key,
	// at any depth, including inside args.
	ErrDuplicateKey = errors.New("scenario: duplicate YAML key")

	// ErrMultipleDocuments is returned when a second YAML document
	// follows the first, even an empty one or a malformed one.
	ErrMultipleDocuments = errors.New("scenario: more than one YAML document")

	// ErrAnchor is returned for any anchor (&name).
	ErrAnchor = errors.New("scenario: YAML anchors are not allowed")

	// ErrAlias is returned when the walk meets an alias node (*name).
	// Through Parse the anchor an alias points to is reported first
	// (as ErrAnchor), so ErrAlias is reachable only on a hand-built
	// tree; it is kept as defense in depth.
	ErrAlias = errors.New("scenario: YAML aliases are not allowed")

	// ErrMergeKey is returned for a plain << merge key or value.
	ErrMergeKey = errors.New("scenario: YAML merge keys are not allowed")

	// ErrExplicitTag is returned for any explicit tag, such as
	// !!str, !!binary, or a custom !tag.
	ErrExplicitTag = errors.New("scenario: explicit YAML tags are not allowed")

	// ErrTooDeep is returned when a node sits deeper than 64
	// levels.
	ErrTooDeep = errors.New("scenario: YAML nesting is too deep")

	// ErrTooManyNodes is returned when the document holds more
	// than 20,000 nodes.
	ErrTooManyNodes = errors.New("scenario: YAML document has too many nodes")

	// ErrUnsupported is returned for a feature of the scenario
	// format that this loader refuses until it is implemented: dars:
	// auto or an omitted dars, authorizers.minimalActAs set to true,
	// and an args string starting with '@' (an include).
	ErrUnsupported = errors.New("scenario: unsupported feature")

	// ErrUnsafeDARPath is returned for a dars entry that is
	// absolute, climbs out of the workspace with "..", or holds a
	// backslash, a NUL, or a Windows drive letter. The error
	// names the entry's position and source line, never its text.
	// The author should list only relative, slash-separated paths
	// that stay inside the workspace.
	ErrUnsafeDARPath = errors.New("scenario: DAR path must be relative and stay inside the workspace")

	// ErrInvalidValue is returned when a value has the wrong form:
	// a version other than 1, a null outside args, a non-string
	// key, a scalar where a list is expected, an empty dars list,
	// or an args scalar that is a decimal, a non-base-10 int, or a
	// bool spelled other than true or false.
	ErrInvalidValue = errors.New("scenario: invalid YAML value")
)

// Wrapped forms of the sentinels above that add a fixed hint. They
// match their sentinel with errors.Is and carry no input text.
var (
	// errDARsAuto explains the dars refusal: only an explicit list is read.
	errDARsAuto = fmt.Errorf("%w: dars: auto is not supported yet; list the DAR paths", ErrUnsupported)
	// errInclude explains the '@' refusal: no include form is defined yet.
	errInclude = fmt.Errorf("%w: includes are not supported yet", ErrUnsupported)
	// errDecimal explains the float refusal: an unquoted 1.5 would become a float.
	errDecimal = fmt.Errorf("%w: decimals are strings; quote the value", ErrInvalidValue)
)

// yamlKeys lists, per walk context, the only mapping keys the format
// allows there (Default deny). Contexts without an entry are not
// key-checked here; the typed decode refuses a mapping in a place
// that wants a scalar or a list. The keys match the yaml tags on
// yamlDoc, yamlStep, yamlCreate, and yamlExercise.
//
// The assertion keys (expect and its children, invariants and its
// children) were added for criterion M2-X1. The same lists are
// published as the "properties" of the matching object in
// schemas/scenario.v1.json, and TestSchemaKeysMatchLoader fails if
// the two drift apart. authorizers lists minimalActAs so that the
// author gets the specific "not supported yet" refusal instead of an
// unknown-key message.
var yamlKeys = map[string][]string{ctxRoot: {"version", "name", "dars", "participants", "parties", "steps", "invariants"},
	ctxStep: {"id", "actAs", "create", "exercise", "disclose", "expect"}, ctxCreate: {"template", "args"}, ctxExercise: {"contract", "choice", "args", "interface"},
	ctxExpect: {"visible", "not_visible", "authorizers", "fails"}, ctxAuthorizers: {"exactly", "includes", "minimalActAs"}, ctxFails: {"category"},
	ctxInvariant: {"never"}, ctxNever: {"party", "sees"}, ctxParticipant: {"name", "parties"}}

// yamlDriveRe matches a Windows drive prefix such as "C:" or "c:x".
// A dars entry with one would name a location outside the workspace
// on Windows, though it looks like a plain relative name elsewhere.
var yamlDriveRe = regexp.MustCompile(`^[A-Za-z]:`)

// yamlIntRe matches the only int text an args value may use: base
// 10, an optional leading minus, no leading zero, no plus sign, and
// no underscore. It exists because YAML also reads
// 0x1A, 0o17, 017, +1, and 1_000 as ints.
var yamlIntRe = regexp.MustCompile(`^-?(0|[1-9][0-9]*)$`)

// YAMLLoader is the [Loader] for scenario files in the scenario
// YAML format. It has no fields; the zero value is ready to use and
// safe for concurrent use. It never calls [Validate], which needs a
// workspace root and runs after the build.
//
// It accepts one document whose root mapping may hold version (the
// int 1 or the string "1", required), name, dars (an explicit,
// non-empty list of relative paths that stay inside the
// workspace, required), parties, steps, and invariants (a
// non-empty list of `never: {party, sees}` rules); a step may hold
// id, actAs, one of create (template, args) or exercise
// (contract, choice, args), on an exercise step only, disclose
// (a non-empty list of $step.created[Template] selectors, each
// naming a contract an earlier step created), and expect (a
// non-empty block of visible, not_visible, authorizers with exactly
// or includes, or fails with a category; see [Expect]).
// Everything else is refused (Default deny), including users,
// secrets, a step's user, and authorizers.minimalActAs set to true
// (not supported yet). The loader stores assertions and never
// evaluates them. After the typed decode it runs the same assertion
// check as [Validate] (checkAssertions), so a bad party name or a bad
// category is refused here, before the build and any JVM start.
// args values map to string, int64, bool, nil, []any, and
// map[string]any.
//
// The parse runs in three stages, all on the same buffer. First a
// byte check (cap, NUL, UTF-8, byte order marks). Then a node pass
// that decodes into a yaml.Node tree and walks it, refusing anchors,
// aliases, merge keys, explicit tags, duplicate or non-string keys,
// unknown keys, nulls outside args, deep nesting, and too many
// nodes. Then a fresh strict decode (KnownFields) into private
// structs, whose version, dars, and args are yaml.Node values that
// house code checks. Both decodes must see exactly one document.
// The checks run in this order so that nothing hostile reaches a
// later stage. Fail closed: anything the stages cannot classify is
// refused.
type YAMLLoader struct{}

// Parse decodes data into a [Document] under the rules on
// [YAMLLoader]. A panic inside the parse is recovered and returned
// as [ErrUnparsable], because an unrecovered panic would exit with
// status 2, the code for a missing prerequisite.
//
// data is the scenario text, already capped by [ReadCapped] or
// [LoadFile]. Format: UTF-8 YAML, at most [MaxScenarioBytes]
// bytes; a longer buffer is refused.
//
// The result is the parsed document on success, with Version "1",
// and nil on error. Users, Secrets, Step.User, and Step.Fails are
// never set.
//
// The error result is nil on success, or an [*Error] wrapping one
// of the sentinels above or [safeio.ErrTooLarge]. It never contains
// input text.
func (YAMLLoader) Parse(data []byte) (*Document, error) {
	return parseGuarded(parseYAML, data)
}

// parseGuarded runs parse and turns a panic into [ErrUnparsable].
// The real work stays in a function without recover so a fuzz
// target can call it and still see a panic as a failure.
//
// parse is the unguarded parse step, normally parseYAML.
//
// data is passed to parse unchanged.
//
// doc is the document parse returned, or nil after a panic.
//
// err is the error parse returned, or an [*Error] wrapping
// [ErrUnparsable] after a panic. The panic value is dropped
// because it may quote input.
func parseGuarded(parse func([]byte) (*Document, error), data []byte) (doc *Document, err error) {
	defer func() {
		// The recovered value is discarded: only the fact of the
		// panic matters, and its text may carry input.
		if recover() != nil {
			doc, err = nil, &Error{Err: ErrUnparsable}
		}
	}()
	return parse(data)
}

// parseYAML is the unguarded body of [YAMLLoader.Parse]; see the
// stages described on [YAMLLoader].
//
// data is the scenario text. Format and limits as on Parse.
//
// The result is the parsed document, or nil on error.
//
// The error result is nil on success, or an [*Error] as described
// on Parse.
func parseYAML(data []byte) (*Document, error) {
	// The cap is checked again here because Parse may be called
	// directly, without ReadCapped.
	if int64(len(data)) > MaxScenarioBytes {
		return nil, &Error{Err: safeio.ErrTooLarge}
	}
	// utf8.Valid also refuses a UTF-16 byte order mark (FE FF or
	// FF FE): bytes 0xFE and 0xFF never occur in UTF-8. The parser
	// would otherwise decode UTF-16 and double the memory of the
	// cap.
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return nil, &Error{Err: ErrEncoding}
	}
	// Exactly one leading UTF-8 byte order mark is stripped, and
	// both passes get the same stripped buffer.
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	// tree is the whole input as one document node from the node
	// pass. Its single child is the root.
	var tree yaml.Node
	if err := decodeOne(data, &tree, ErrUnparsable); err != nil {
		return nil, err
	}
	// The format's root is always a mapping; a lone scalar or a
	// list is a wrong shape.
	if tree.Kind != yaml.DocumentNode || len(tree.Content) != 1 || tree.Content[0].Kind != yaml.MappingNode {
		return nil, &Error{Err: ErrInvalidValue}
	}
	if err := (&yamlWalk{}).walk(tree.Content[0], 1, ctxRoot); err != nil {
		return nil, err
	}
	// raw is the strict typed decode of the same bytes, made only
	// after the node pass accepted them.
	var raw yamlDoc
	if err := decodeOne(data, &raw, ErrInvalidValue); err != nil {
		return nil, err
	}
	return raw.document()
}

// decodeOne decodes the first YAML document of data into v with a
// fresh decoder and then requires the stream to end, so a second
// document cannot hide behind a valid first one.
//
// data is the checked scenario text.
//
// v is the decode target: a *yaml.Node for the node pass or a
// *yamlDoc for the typed pass. It is never a map or an interface.
//
// fail is the sentinel for a failed first decode: [ErrUnparsable]
// for the node pass (a syntax error) and [ErrInvalidValue] for the
// typed pass (a wrong shape, since the syntax already parsed).
//
// The error result is nil when exactly one document decoded. It is
// an [*Error] wrapping [ErrEmptyScenario] when there is no
// document, [ErrMultipleDocuments] when anything but the end of
// the stream follows, or fail. The library's message is dropped
// because it can quote input.
func decodeOne(data []byte, v any, fail error) error {
	// dec reads from a private reader over data, so the two passes
	// never share parser state. KnownFields refuses a key with no
	// struct field in the typed pass; it has no effect on a
	// yaml.Node target.
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(v); errors.Is(err, io.EOF) {
		return &Error{Err: ErrEmptyScenario}
	} else if err != nil {
		return &Error{Err: fail}
	}
	// extra receives a second document, if any. A null second
	// document decodes without error, so only io.EOF passes.
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return &Error{Err: ErrMultipleDocuments}
	}
	return nil
}

// yamlErr wraps sentinel in an [*Error] whose Detail is the node's
// source line, the only input-derived fact an error may carry.
//
// sentinel is the classifying error, one of the sentinels above
// or a wrapped form of one.
//
// n is the offending node. A nil node, or one with no line (Line 0,
// as for an absent key), gives an empty Detail.
//
// The result is never nil.
func yamlErr(sentinel error, n *yaml.Node) error {
	if n == nil || n.Line <= 0 {
		return &Error{Err: sentinel}
	}
	return &Error{Err: sentinel, Detail: safeio.DisplayPath(fmt.Sprintf("line %d", n.Line))}
}

// yamlUnknownKey reports a mapping key that ctx does not allow. The
// Detail names the key (cleaned with safeio.DisplayPath, printed with
// %q, and clipped) and the source line, so the author sees which key
// to fix without the value of a hostile key being echoed unescaped.
//
// k is the key node.
//
// allowed is ctx's list of allowed keys, in the order the docs list
// them.
//
// The result is an [*Error] wrapping [ErrUnknownField].
func yamlUnknownKey(k *yaml.Node, allowed []string) error {
	key := safeio.DisplayPath(k.Value)
	if len(key) > 40 {
		key = key[:40] + "…"
	}
	detail := fmt.Sprintf("%q; allowed keys here: %s", key, strings.Join(allowed, ", "))
	if k.Line > 0 {
		detail += fmt.Sprintf("; line %d", k.Line)
	}
	return &Error{Err: ErrUnknownField, Detail: detail}
}

// yamlWalk is the node pass over one parsed tree. Its zero value is
// ready for one walk; it is not safe for concurrent use.
type yamlWalk struct {
	// nodes is how many nodes the walk has entered so far, keys
	// included. Unit: nodes. It only grows, and the walk stops
	// with [ErrTooManyNodes] once it passes maxYAMLNodes.
	nodes int
}

// walk checks n and everything below it, depth first, against the
// node-pass rules on [YAMLLoader], and stops at the first failure.
// It never follows an alias, so a self-referencing anchor cannot
// loop, and it checks depth before descending, so recursion never
// goes past maxYAMLDepth+1 walk frames.
//
// n is the node to check. It must be non-nil.
//
// depth is n's level, with the root mapping at 1. Unit: levels.
//
// ctx is the walk context of n, one of the ctx constants.
//
// The error result is nil when the subtree passes, or an [*Error]
// wrapping the sentinel for the first rule it breaks.
func (w *yamlWalk) walk(n *yaml.Node, depth int, ctx string) error {
	w.nodes++
	switch {
	case depth > maxYAMLDepth:
		return yamlErr(ErrTooDeep, n)
	case w.nodes > maxYAMLNodes:
		return yamlErr(ErrTooManyNodes, n)
	case n.Kind == yaml.AliasNode:
		return yamlErr(ErrAlias, n)
	case n.Anchor != "":
		return yamlErr(ErrAnchor, n)
	// The parser sets TaggedStyle for every explicit tag except
	// the bare non-specific "!", which it resolves like an
	// untagged node, so that form cannot change a type.
	case n.Style&yaml.TaggedStyle != 0:
		return yamlErr(ErrExplicitTag, n)
	case n.Kind == yaml.ScalarNode && n.ShortTag() == "!!merge":
		return yamlErr(ErrMergeKey, n)
	// A null outside args would silently become an empty string
	// or list in the typed decode.
	case n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null" && ctx != ctxArgs:
		return yamlErr(ErrInvalidValue, n)
	case n.Kind == yaml.MappingNode:
		return w.mapping(n, depth, ctx)
	case n.Kind == yaml.SequenceNode:
		// c is one sequence entry, one level below n.
		for _, c := range n.Content {
			if err := w.walk(c, depth+1, childCtx(ctx, "", true)); err != nil {
				return err
			}
		}
	case n.Kind != yaml.ScalarNode:
		return yamlErr(ErrUnparsable, n)
	}
	return nil
}

// mapping checks a mapping node's keys and walks its values. Each
// key must be an untagged plain-or-quoted string, unique in the
// mapping, and, where ctx has a key list, on that list.
//
// n is the mapping node. Its Content alternates key and value.
//
// depth is n's level. Keys and values sit at depth+1.
//
// ctx is n's walk context.
//
// The error result is as on walk.
func (w *yamlWalk) mapping(n *yaml.Node, depth int, ctx string) error {
	// seen holds the key texts already met in n, to find repeats.
	seen := make(map[string]bool, len(n.Content)/2)
	// allowed is ctx's key list; checked is false when ctx has
	// none, so keys are not compared.
	allowed, checked := yamlKeys[ctx]
	// i indexes the key of each pair; i+1 is its value.
	for i := 0; i+1 < len(n.Content); i += 2 {
		// k is the pair's key node.
		k := n.Content[i]
		if err := w.walk(k, depth+1, ctx); err != nil {
			return err
		}
		switch {
		case k.Kind != yaml.ScalarNode || k.ShortTag() != "!!str":
			return yamlErr(ErrInvalidValue, k)
		case seen[k.Value]:
			return yamlErr(ErrDuplicateKey, k)
		case checked && !slices.Contains(allowed, k.Value):
			return yamlUnknownKey(k, allowed)
		}
		seen[k.Value] = true
		if err := w.walk(n.Content[i+1], depth+1, childCtx(ctx, k.Value, false)); err != nil {
			return err
		}
	}
	return nil
}

// childCtx returns the walk context of a child node: anything
// below args stays args, an entry of the steps list is a step, the
// value of root "steps" is the steps list, the value of a step's
// "create" or "exercise" is that body, a create or exercise "args"
// value is args, a step's "expect" is the expect block with its
// "authorizers" and "fails" children, the root "invariants" is a
// list whose entries are invariants and whose "never" is a never
// rule, and anything else is a plain value.
//
// ctx is the parent's walk context.
//
// key is the mapping key above the child, for example "create".
// It is ignored when seq is true.
//
// seq is true when the parent is a sequence and the child is one
// of its entries, false when the child is a mapping value.
//
// The result is one of the ctx constants.
func childCtx(ctx, key string, seq bool) string {
	switch {
	case ctx == ctxArgs || (!seq && key == "args" && (ctx == ctxCreate || ctx == ctxExercise)):
		return ctxArgs
	case seq && ctx == ctxSteps:
		return ctxStep
	case !seq && ctx == ctxRoot && key == "steps":
		return ctxSteps
	case !seq && ctx == ctxStep && (key == ctxCreate || key == ctxExercise):
		return key
	case !seq && ctx == ctxStep && key == ctxExpect:
		return ctxExpect
	case !seq && ctx == ctxExpect && (key == ctxAuthorizers || key == ctxFails):
		return key
	case !seq && ctx == ctxRoot && key == ctxInvariants:
		return ctxInvariants
	case seq && ctx == ctxInvariants:
		return ctxInvariant
	case !seq && ctx == ctxInvariant && key == ctxNever:
		return ctxNever
	case !seq && ctx == ctxRoot && key == ctxParticipants:
		return ctxParticipants
	case seq && ctx == ctxParticipants:
		return ctxParticipant
	}
	return ctxValue
}

// yamlDoc is the typed-decode target for the root mapping. Every
// field has an explicit yaml tag, because the library's default key
// is the lowercased field name. It has no bool
// field. The zero value is an absent document.
type yamlDoc struct {
	// Version is the raw version node, checked by document as the
	// untagged scalar 1 or "1". Kind 0 means absent.
	Version yaml.Node `yaml:"version"`
	// Name is the scenario title, copied to [Document.Name].
	Name string `yaml:"name"`
	// DARs is the raw dars node, checked by yamlDARs.
	// Kind 0 means absent.
	DARs yaml.Node `yaml:"dars"`
	// Participants is the optional multi-participant topology list,
	// copied to [Document.Participants].
	Participants []yamlParticipant `yaml:"participants"`
	// Parties is the declared party list, copied to
	// [Document.Parties].
	Parties []string `yaml:"parties"`
	// Steps is the step list, mapped one to one onto
	// [Document.Steps].
	Steps []yamlStep `yaml:"steps"`
	// Invariants is the raw invariants node, checked by
	// yamlInvariants. Kind 0 means absent.
	Invariants yaml.Node `yaml:"invariants"`
}

// yamlParticipant is the typed-decode target for one entry in the
// optional top-level participants list.
type yamlParticipant struct {
	// Name is the logical participant name, copied to
	// runmodel.Participant.Name.
	Name string `yaml:"name"`
	// Parties are the scenario party names hosted on this participant,
	// copied to runmodel.Participant.Parties.
	Parties []string `yaml:"parties"`
}

// yamlStep is the typed-decode target for one step. Fields follow
// the same tag rule as yamlDoc.
type yamlStep struct {
	// ID is the step id, copied to [Step.ID].
	ID string `yaml:"id"`
	// ActAs is the acting party list, copied to [Step.ActAs]. The
	// key is the camel-case "actAs".
	ActAs []string `yaml:"actAs"`
	// Create is the create body, or nil when absent.
	Create *yamlCreate `yaml:"create"`
	// Exercise is the exercise body, or nil when absent.
	Exercise *yamlExercise `yaml:"exercise"`
	// Disclose is the raw disclose node, checked by yamlDisclose.
	// Kind 0 means absent.
	Disclose yaml.Node `yaml:"disclose"`
	// Expect is the raw expect node, checked by yamlExpect. Kind 0
	// means absent.
	Expect yaml.Node `yaml:"expect"`
}

// yamlCreate is the typed-decode target for a create body.
type yamlCreate struct {
	// Template is the template name, copied to
	// runmodel.Create.Template.
	Template string `yaml:"template"`
	// Args is the raw args node, walked by yamlArgs. It is a
	// yaml.Node, not a map or an interface, so the library builds
	// no Go values from it.
	Args yaml.Node `yaml:"args"`
}

// yamlExercise is the typed-decode target for an exercise body.
type yamlExercise struct {
	// Contract is the contract reference, copied to
	// runmodel.Exercise.Contract.
	Contract string `yaml:"contract"`
	// Choice is the choice name, copied to runmodel.Exercise.Choice.
	Choice string `yaml:"choice"`
	// Args is the raw args node, as on yamlCreate.
	Args yaml.Node `yaml:"args"`
	// Interface is the optional interface identifier of a direct
	// interface exercise, copied to runmodel.Exercise.Interface.
	// Empty when the key is absent.
	Interface string `yaml:"interface"`
}

// document maps the typed decode onto a [Document], checking the
// version and dars nodes and walking each step's args.
//
// raw is the typed decode of an input that passed the node pass.
//
// The result is the new document, or nil on error.
//
// The error result is nil on success, or an [*Error] wrapping
// [ErrInvalidValue] or [ErrUnsupported].
func (raw *yamlDoc) document() (*Document, error) {
	// tag is the version node's resolved type: !!int for 1 and
	// !!str for "1".
	tag := raw.Version.ShortTag()
	if raw.Version.Kind != yaml.ScalarNode || raw.Version.Value != "1" || (tag != "!!int" && tag != "!!str") {
		return nil, yamlErr(ErrInvalidValue, &raw.Version)
	}
	// dars is the explicit DAR path list; err is reused for each
	// step's args below.
	dars, err := yamlDARs(&raw.DARs)
	if err != nil {
		return nil, err
	}
	// doc is the result, filled step by step below.
	doc := &Document{Version: "1", Name: raw.Name, DARs: dars, Parties: raw.Parties}
	if len(raw.Participants) > 0 {
		doc.Participants = make([]runmodel.Participant, len(raw.Participants))
		for i, p := range raw.Participants {
			doc.Participants[i] = runmodel.Participant{Name: p.Name, Parties: p.Parties}
		}
	}
	// s is one typed step, in file order.
	for _, s := range raw.Steps {
		// st is s mapped onto [Step]; its Create and Exercise
		// get their args from yamlArgs below.
		st := Step{ID: s.ID, ActAs: s.ActAs}
		if s.Create != nil {
			st.Create = &runmodel.Create{Template: s.Create.Template}
			if st.Create.Args, err = yamlArgs(&s.Create.Args); err != nil {
				return nil, err
			}
		}
		if s.Exercise != nil {
			st.Exercise = &runmodel.Exercise{Contract: s.Exercise.Contract, Choice: s.Exercise.Choice, Interface: s.Exercise.Interface}
			if st.Exercise.Args, err = yamlArgs(&s.Exercise.Args); err != nil {
				return nil, err
			}
		}
		if st.Disclose, err = yamlDisclose(&s.Disclose, s.ID, s.Exercise != nil); err != nil {
			return nil, err
		}
		if st.Expect, err = yamlExpect(&s.Expect); err != nil {
			return nil, err
		}
		doc.Steps = append(doc.Steps, st)
	}
	if doc.Invariants, err = yamlInvariants(&raw.Invariants); err != nil {
		return nil, err
	}
	// The assertion check is the one Validate runs. It runs here too,
	// so a bad party name or category is refused before the build
	// (and so before any JVM starts), not after it. Its detail names
	// input text, which a loader error may not carry, so only the
	// source line of the offending block is kept.
	// The interface check is the one Validate runs, for the same
	// reason as the assertion check above.
	if at, perr := interfaceProblem(*doc); perr != nil {
		var se *Error
		// The typed decode keeps no source node for the exercise
		// body, so the loader error carries the cleaned step id
		// from the check's Detail instead of a line number.
		_ = at
		if errors.As(perr, &se) {
			return nil, perr
		}
		return nil, yamlErr(ErrInvalidValue, nil)
	}
	if at, perr := assertionsProblem(*doc); perr != nil {
		var se *Error
		node := &raw.Invariants
		if at >= 0 {
			node = &raw.Steps[at].Expect
		}
		if errors.As(perr, &se) {
			return nil, yamlErr(se.Err, node)
		}
		return nil, yamlErr(ErrInvalidValue, node)
	}
	return doc, nil
}

// yamlMapPairs splits a mapping node into its key and value nodes.
// The node pass has already refused a non-string key, a duplicate
// key and (where the context lists keys) an unknown key, so the
// callers below only switch on key text and keep a default branch
// for defense in depth.
//
// n is a mapping node. The result has one entry per pair, in file
// order.
func yamlMapPairs(n *yaml.Node) (keys, vals []*yaml.Node) {
	for i := 0; i+1 < len(n.Content); i += 2 {
		keys, vals = append(keys, n.Content[i]), append(vals, n.Content[i+1])
	}
	return keys, vals
}

// yamlNonEmptyMap reports whether n is a mapping with at least one
// pair. It is the shape rule behind every assertion block: an empty
// block would be a silently accepted assertion that checks nothing.
func yamlNonEmptyMap(n *yaml.Node) bool {
	return n.Kind == yaml.MappingNode && len(n.Content) > 0
}

// yamlStringList decodes a non-empty sequence of plain strings, for
// example the parties of an authorizers list or the templates of a
// visible entry.
//
// n is the node. The error result is nil on success, or an [*Error]
// wrapping [ErrInvalidValue] with the line of the first node that
// is not a string, or of n itself when it is not a non-empty list.
// An entry that YAML reads as a number, a bool, or null is not a
// string, so `[1]` and `[true]` are refused instead of being turned
// into text.
func yamlStringList(n *yaml.Node) ([]string, error) {
	if n.Kind != yaml.SequenceNode || len(n.Content) == 0 {
		return nil, yamlErr(ErrInvalidValue, n)
	}
	out := make([]string, 0, len(n.Content))
	for _, c := range n.Content {
		if c.Kind != yaml.ScalarNode || c.ShortTag() != "!!str" {
			return nil, yamlErr(ErrInvalidValue, c)
		}
		out = append(out, c.Value)
	}
	return out, nil
}

// yamlScalarString returns the text of a plain string scalar node,
// or an [*Error] wrapping [ErrInvalidValue] when n is anything else
// (a number, a bool, a mapping, a sequence).
func yamlScalarString(n *yaml.Node) (string, error) {
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" {
		return "", yamlErr(ErrInvalidValue, n)
	}
	return n.Value, nil
}

// yamlExpect decodes a step's expect node.
//
// n is the raw node; Kind 0 means the key was absent and gives nil.
// Present, it must be a non-empty mapping of visible, not_visible,
// authorizers, and fails; the form of each value is checked by the
// helpers below, and the rules between them (a fails assertion
// alone, declared parties, legal templates) by [checkExpect].
//
// The result is the block, or nil when absent or on error. The error
// result is nil on success, or an [*Error] from a helper.
func yamlExpect(n *yaml.Node) (*Expect, error) {
	if n.Kind == 0 {
		return nil, nil
	}
	if !yamlNonEmptyMap(n) {
		return nil, yamlErr(ErrInvalidValue, n)
	}
	e := &Expect{}
	keys, vals := yamlMapPairs(n)
	for i, k := range keys {
		var err error
		switch k.Value {
		case "visible":
			e.Visible, err = yamlPartyTemplates(vals[i])
		case "not_visible":
			e.NotVisible, err = yamlPartyTemplates(vals[i])
		case "authorizers":
			e.Authorizers, err = yamlAuthorizers(vals[i])
		case "fails":
			e.Fails, err = yamlFails(vals[i])
		default:
			err = yamlUnknownKey(k, yamlKeys[ctxExpect])
		}
		if err != nil {
			return nil, err
		}
	}
	return e, nil
}

// yamlPartyTemplates decodes a visible or not_visible value: a
// non-empty mapping from a party name to a non-empty list of
// template strings.
//
// n is the value node. The result keeps the file order. The error
// result is nil on success, or an [*Error] wrapping
// [ErrInvalidValue].
func yamlPartyTemplates(n *yaml.Node) ([]PartyTemplates, error) {
	if !yamlNonEmptyMap(n) {
		return nil, yamlErr(ErrInvalidValue, n)
	}
	keys, vals := yamlMapPairs(n)
	out := make([]PartyTemplates, 0, len(keys))
	for i, k := range keys {
		templates, err := yamlStringList(vals[i])
		if err != nil {
			return nil, err
		}
		out = append(out, PartyTemplates{Party: k.Value, Templates: templates})
	}
	return out, nil
}

// yamlAuthorizers decodes an authorizers value: a non-empty mapping
// of exactly and includes (each a non-empty list of party names) and
// minimalActAs.
//
// minimalActAs is the one key with a bool value. true is refused
// with [errMinimalActAs] (not supported yet, exit 4) at the line of
// the key; false means "do not run that extra check", which is also
// what omitting it means, so it is accepted and dropped; any other
// value is [ErrInvalidValue]. Whether exactly or includes is present,
// and not both, is checked by [checkAuthorizers].
//
// n is the value node. The error result is nil on success, or an
// [*Error].
func yamlAuthorizers(n *yaml.Node) (*Authorizers, error) {
	if !yamlNonEmptyMap(n) {
		return nil, yamlErr(ErrInvalidValue, n)
	}
	a := &Authorizers{}
	keys, vals := yamlMapPairs(n)
	for i, k := range keys {
		var err error
		switch k.Value {
		case "exactly":
			a.Exactly, err = yamlStringList(vals[i])
		case "includes":
			a.Includes, err = yamlStringList(vals[i])
		case "minimalActAs":
			v := vals[i]
			switch {
			case v.Kind == yaml.ScalarNode && v.ShortTag() == "!!bool" && v.Value == "true":
				err = yamlErr(errMinimalActAs, k)
			case v.Kind == yaml.ScalarNode && v.ShortTag() == "!!bool" && v.Value == "false":
			default:
				err = yamlErr(ErrInvalidValue, v)
			}
		default:
			err = yamlUnknownKey(k, yamlKeys[ctxAuthorizers])
		}
		if err != nil {
			return nil, err
		}
	}
	return a, nil
}

// yamlFails decodes a fails value: a mapping whose only key is
// category, with a string value. Whether the word is on
// [FailCategories] is checked by [checkExpect].
//
// n is the value node. The error result is nil on success, or an
// [*Error] wrapping [ErrInvalidValue].
func yamlFails(n *yaml.Node) (*FailsExpect, error) {
	if !yamlNonEmptyMap(n) {
		return nil, yamlErr(ErrInvalidValue, n)
	}
	keys, vals := yamlMapPairs(n)
	f := &FailsExpect{}
	for i, k := range keys {
		if k.Value != "category" {
			return nil, yamlUnknownKey(k, yamlKeys[ctxFails])
		}
		cat, err := yamlScalarString(vals[i])
		if err != nil {
			return nil, err
		}
		f.Category = cat
	}
	return f, nil
}

// yamlInvariants decodes the root invariants node: absent gives nil;
// present it must be a non-empty list, and each entry a non-empty
// mapping whose key is never, with party and sees strings.
//
// n is the raw node; Kind 0 means absent. The error result is nil on
// success, or an [*Error] wrapping [ErrInvalidValue]. Declared
// parties and template form are checked by [checkInvariant].
func yamlInvariants(n *yaml.Node) ([]Invariant, error) {
	if n.Kind == 0 {
		return nil, nil
	}
	if n.Kind != yaml.SequenceNode || len(n.Content) == 0 {
		return nil, yamlErr(ErrInvalidValue, n)
	}
	out := make([]Invariant, 0, len(n.Content))
	for _, entry := range n.Content {
		if !yamlNonEmptyMap(entry) {
			return nil, yamlErr(ErrInvalidValue, entry)
		}
		keys, vals := yamlMapPairs(entry)
		var inv Invariant
		for i, k := range keys {
			if k.Value != "never" {
				return nil, yamlUnknownKey(k, yamlKeys[ctxInvariant])
			}
			nv, err := yamlNever(vals[i])
			if err != nil {
				return nil, err
			}
			inv.Never = nv
		}
		out = append(out, inv)
	}
	return out, nil
}

// yamlNever decodes the value of an invariant's never key: a mapping
// with both party and sees, each a string.
//
// n is the value node. The error result is nil on success, or an
// [*Error] wrapping [ErrInvalidValue] (also when party or sees is
// missing, at the line of n).
func yamlNever(n *yaml.Node) (*Never, error) {
	if !yamlNonEmptyMap(n) {
		return nil, yamlErr(ErrInvalidValue, n)
	}
	keys, vals := yamlMapPairs(n)
	nv := &Never{}
	// have records which of the two required keys were seen.
	var haveParty, haveSees bool
	for i, k := range keys {
		s, err := yamlScalarString(vals[i])
		if err != nil {
			return nil, err
		}
		switch k.Value {
		case "party":
			nv.Party, haveParty = s, true
		case "sees":
			nv.Sees, haveSees = s, true
		default:
			return nil, yamlUnknownKey(k, yamlKeys[ctxNever])
		}
	}
	if !haveParty || !haveSees {
		return nil, yamlErr(ErrInvalidValue, n)
	}
	return nv, nil
}

// yamlDisclose checks a step's disclose node: absent means no
// disclosure (nil); otherwise it must sit on an exercise step and be
// a non-empty sequence of plain strings, each a selector that parses
// as a created-contract selector ($step.created[Template]). A
// $step.result selector is refused: only a contract the run created
// can be disclosed. The loader does not know the earlier steps;
// [Validate] checks that each selector names one.
//
// n is the raw disclose node; Kind 0 means the key was absent.
//
// id is the step id, for the error detail. exercise is true when
// the step has an exercise body.
//
// The result is the selector list, or nil when absent. The error
// result is nil on success, or an [*Error] wrapping
// [ErrInvalidValue] whose Detail names the step and the line.
func yamlDisclose(n *yaml.Node, id string, exercise bool) ([]string, error) {
	if n.Kind == 0 {
		return nil, nil
	}
	// bad builds the error for node c, naming the step and the line.
	bad := func(c *yaml.Node, why string) error {
		return &Error{Err: ErrInvalidValue, Detail: safeio.DisplayPath(fmt.Sprintf("step %q: disclose %s, line %d", id, why, c.Line))}
	}
	switch {
	case !exercise:
		return nil, bad(n, "is allowed only on an exercise step")
	case n.Kind != yaml.SequenceNode || len(n.Content) == 0:
		return nil, bad(n, "must be a non-empty list of selectors")
	}
	out := make([]string, 0, len(n.Content))
	for _, c := range n.Content {
		if c.Kind != yaml.ScalarNode || c.ShortTag() != "!!str" {
			return nil, bad(c, "entries must be strings")
		}
		sel, err := selector.Parse(c.Value)
		if err != nil || sel.Kind != selector.KindCreated {
			return nil, bad(c, "entries must be $step.created[Template] selectors")
		}
		out = append(out, c.Value)
	}
	return out, nil
}

// yamlDARs checks the dars node: it must be an explicit, non-empty
// sequence of scalars, each a path that [unsafeDARPath] accepts.
// "auto" and an absent key are refused as not
// supported yet, never turned into an empty list or a path named
// auto. An explicit empty list is refused as an invalid value;
// [Validate] judges the paths.
//
// n is the raw dars node; Kind 0 means the key was absent.
//
// The result is the path list, non-empty, or nil on error.
//
// The error result is nil on success, or an [*Error] wrapping
// [ErrUnsupported], [ErrInvalidValue], or [ErrUnsafeDARPath].
func yamlDARs(n *yaml.Node) ([]string, error) {
	switch {
	case n.Kind == 0, n.Kind == yaml.ScalarNode && n.Value == "auto":
		return nil, yamlErr(errDARsAuto, n)
	case n.Kind != yaml.SequenceNode || len(n.Content) == 0:
		return nil, yamlErr(ErrInvalidValue, n)
	}
	// out collects the path texts in file order.
	out := make([]string, 0, len(n.Content))
	// i is the entry's position and c the entry.
	for i, c := range n.Content {
		if c.Kind != yaml.ScalarNode {
			return nil, yamlErr(ErrInvalidValue, c)
		}
		if unsafeDARPath(c.Value) {
			return nil, yamlErr(fmt.Errorf("%w: dars[%d]", ErrUnsafeDARPath, i), c)
		}
		out = append(out, c.Value)
	}
	return out, nil
}

// unsafeDARPath reports whether a dars entry could name a place
// outside the workspace: an absolute path, a path that still climbs
// out with ".." after path.Clean folds the dot segments, or one with
// a backslash, a NUL, or a Windows drive prefix. The loader reads no
// files, so this is an early refusal of text; [Validate] and
// [ReadDARs] still judge the real files. A NUL can arrive through a
// YAML escape, which the raw byte check does not see.
//
// p is the entry text, such as "lib/app.dar".
//
// The result is true when the entry must be refused.
func unsafeDARPath(p string) bool {
	if strings.ContainsAny(p, "\\\x00") || yamlDriveRe.MatchString(p) || path.IsAbs(p) {
		return true
	}
	// c is p with "." and "x/.." segments folded away, so
	// "lib/../../x" shows its true start.
	c := path.Clean(p)
	return c == ".." || strings.HasPrefix(c, "../")
}

// yamlArgs walks an args node into the map the runner sends to the
// ledger. An absent args gives a nil map; a present
// args must be a mapping.
//
// n is the raw args node.
//
// The result is the args map, or nil when absent or on error.
//
// The error result is nil on success, or an [*Error] from
// yamlValue or for a non-mapping args.
func yamlArgs(n *yaml.Node) (map[string]any, error) {
	if n.Kind == 0 {
		return nil, nil
	}
	if n.Kind != yaml.MappingNode {
		return nil, yamlErr(ErrInvalidValue, n)
	}
	// v is the walked mapping, a map[string]any on success and
	// nil on error.
	v, err := yamlValue(n)
	// m is v as a map; the comma-ok form leaves it nil when v is
	// nil, so no panic is possible on the error path.
	m, _ := v.(map[string]any)
	return m, err
}

// yamlValue converts one args node and its children to Go values.
// Recursion is bounded because the node pass already limited depth
// and node count on the same bytes, and keys are known to be unique
// strings.
//
// n is the node to convert.
//
// The result is a map[string]any, []any, or the yamlScalar value.
//
// The error result is nil on success, or an [*Error] for the first
// refused scalar or an unexpected node kind.
func yamlValue(n *yaml.Node) (any, error) {
	switch n.Kind {
	case yaml.MappingNode:
		// m is the converted mapping.
		m := make(map[string]any, len(n.Content)/2)
		// i indexes each key; i+1 is its value.
		for i := 0; i+1 < len(n.Content); i += 2 {
			// v is the converted value of the pair.
			v, err := yamlValue(n.Content[i+1])
			if err != nil {
				return nil, err
			}
			m[n.Content[i].Value] = v
		}
		return m, nil
	case yaml.SequenceNode:
		// s is the converted sequence, in order.
		s := make([]any, 0, len(n.Content))
		// c is one entry.
		for _, c := range n.Content {
			// v is the converted entry.
			v, err := yamlValue(c)
			if err != nil {
				return nil, err
			}
			s = append(s, v)
		}
		return s, nil
	case yaml.ScalarNode:
		return yamlScalar(n)
	}
	return nil, yamlErr(ErrInvalidValue, n)
}

// yamlScalar converts one args scalar by its resolved type: a
// string as is, unless it starts with '@' (an include, which is not
// supported yet); a timestamp-looking plain scalar as its text;
// null as nil; a bool only when spelled true or false; an int only
// in plain base 10 that fits int64; and never a decimal, which must
// be quoted because an unquoted one would become a float.
//
// n is the scalar node.
//
// The result is a string, int64, bool, or nil.
//
// The error result is nil on success, or an [*Error] wrapping
// [ErrUnsupported] or [ErrInvalidValue].
func yamlScalar(n *yaml.Node) (any, error) {
	switch n.ShortTag() {
	// A timestamp-looking plain scalar is kept as its text, like a
	// string. Neither may start with '@'.
	case "!!str", "!!timestamp":
		if n.Value != "" && n.Value[0] == '@' {
			return nil, yamlErr(errInclude, n)
		}
		return n.Value, nil
	case "!!null":
		return nil, nil
	case "!!bool":
		if n.Value == "true" || n.Value == "false" {
			return n.Value == "true", nil
		}
	case "!!int":
		// i is the parsed value; perr reports a value that does not
		// fit int64. The pattern refuses the other YAML int forms.
		if i, perr := strconv.ParseInt(n.Value, 10, 64); perr == nil && yamlIntRe.MatchString(n.Value) {
			return i, nil
		}
	case "!!float":
		return nil, yamlErr(errDecimal, n)
	}
	return nil, yamlErr(ErrInvalidValue, n)
}
