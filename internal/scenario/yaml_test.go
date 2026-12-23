// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario

import (
	"errors"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/spinnaker-wind/canton-dx/internal/runner"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
)

// okYAML is a small scenario the loader must accept: the unquoted
// version form, one create step whose args use every scalar kind
// the loader maps (string, base-10 int, bool literal, null, a
// timestamp-looking date kept as text, a sequence, and a nested
// mapping), and one exercise step with empty args. Table rows
// change one piece of it so each failure maps to one rule.
const okYAML = `version: 1
name: demo
dars: [lib/app.dar]
parties: [Alice, Bob]
steps:
  - {id: mk, actAs: [Alice], create: {template: "M:T", args: {owner: $Alice, n: -7, ok: true, none: null, when: 2001-12-14, tags: [a, "b"], inner: {k: v}}}}
  - {id: go, actAs: [Bob], exercise: {contract: "$mk.created[M:T]", choice: Accept, args: {}}}
`

// canary is a marker that occurs nowhere in the loader's own error
// text. Rejection rows put it inside hostile values so the table
// can check that no error ever echoes input.
const canary = "ZQXCANARY"

// TestYAMLLoaderAcceptsScenario checks that a well-formed scenario
// maps onto [Document] field by field through the real load path
// ([LoadReader]): version normalized to "1", the explicit DAR
// list, parties, both step kinds, and each args scalar with the Go
// type the runner sends to the ledger. It matters because a silent
// type change (an int that arrives as a string) would change what
// the ledger receives.
func TestYAMLLoaderAcceptsScenario(t *testing.T) {
	// want is the exact document okYAML must produce. Users,
	// Secrets, Step.User, and Step.Fails stay zero because the
	// loader never fills them.
	want := &Document{Version: "1", Name: "demo", DARs: []string{"lib/app.dar"}, Parties: []string{"Alice", "Bob"}, Steps: []Step{
		{ID: "mk", ActAs: []string{"Alice"}, Create: &runner.Create{Template: "M:T", Args: map[string]any{"owner": "$Alice", "n": int64(-7),
			"ok": true, "none": nil, "when": "2001-12-14", "tags": []any{"a", "b"}, "inner": map[string]any{"k": "v"}}}},
		{ID: "go", ActAs: []string{"Bob"}, Exercise: &runner.Exercise{Contract: "$mk.created[M:T]", Choice: "Accept", Args: map[string]any{}}},
	}}
	// got is the loaded document and err any load failure, both
	// from the production path a caller uses.
	if got, err := LoadReader(strings.NewReader(okYAML), YAMLLoader{}); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got (%#v, %v), want %#v", got, err, want)
	}
}

// withYAML returns okYAML with the first occurrence of old replaced
// by repl, so a table row states only the piece it changes.
//
// old is exact text from okYAML, for example "name: demo". If it is
// missing, okYAML comes back unchanged and the row fails because the
// document loads.
//
// repl is the new text, for example "name: ~".
//
// The result is the changed document.
func withYAML(old, repl string) string { return strings.Replace(okYAML, old, repl, 1) }

// yamlRejectCases maps each input the loader must refuse to the
// sentinel its error must match. It has at least one input for
// each class of hostile input a strict loader must refuse
// (oversized input, unknown keys, duplicate keys, multiple
// documents, anchors and aliases, merge keys, and deep nesting),
// plus the fail-closed defaults; part 2 covers the rest. The
// trailing comment on each row says what the row proves. Rows put
// [canary] inside the hostile value. The table is shared by
// TestYAMLLoaderRejects and the seeds of FuzzYAMLLoader.
var yamlRejectCases = map[string]error{
	"":                                   ErrEmptyScenario, // empty input
	"name: \"" + canary + "\n":           ErrUnparsable,    // a syntax error
	okYAML + "users: [" + canary + "]\n": ErrUnknownField,  // users is not a scenario key
	withYAML("args: {}", "args: {a: 1, a: "+canary+"}"): ErrDuplicateKey, // a duplicate key inside args
	okYAML + "---\n": ErrMultipleDocuments, // a second document that is only null
	withYAML("args: {}", "args: {a: &x "+canary+", b: *x}"):                                ErrAnchor,           // an anchor and its alias, through Parse
	okYAML + "<<: {zz: " + canary + "}\n":                                                  ErrMergeKey,         // a merge key
	withYAML("[lib/app.dar]", "auto"):                                                      ErrUnsupported,      // dars: auto is not supported yet
	withYAML("actAs: [Bob],", "actAs: [Bob], expect: {not_visible: {Bob: ["+canary+"]}},"): ErrInvalidAssertion, // a bad template reference in expect; the canary stays out of the error
	withYAML("actAs: [Bob],", "actAs: [Bob], expect: {not_visible: ["+canary+"]},"):        ErrInvalidValue,     // expect.not_visible must be a party mapping, not a list
	withYAML("actAs: [Bob],", "actAs: [Bob], expect: {visibel: {Bob: ["+canary+"]}},"):     ErrUnknownField,     // an unknown key inside expect
	strings.Repeat("#", int(MaxScenarioBytes)+1):                                           safeio.ErrTooLarge,  // one byte over the cap
	okYAML + "invariants: [" + canary + "]\n":                                              ErrInvalidValue,     // an invariants entry must be a mapping
	withYAML("choice: Accept", "choise: "+canary):                                          ErrUnknownField,     // an unknown key below the root
	withYAML("dars: [lib/app.dar]\n", ""):                                                  ErrUnsupported,      // dars omitted
	withYAML("args: {}", "args: {p: \"@"+canary+"\"}"):                                     ErrUnsupported,      // an '@' include is not supported yet
	withYAML("[lib/app.dar]", "[]"):                                                        ErrInvalidValue,     // an empty dars list
	withYAML("args: {}", "args: {d: "+strings.Repeat("[", 60)+strings.Repeat("]", 60)+"}"): ErrTooDeep,          // the innermost list at depth 65, through Parse
	strings.Repeat("[", 1<<16):                                                             ErrUnparsable,       // 65,536 unterminated lists, through the library's own nesting path
	withYAML("[lib/app.dar]", "[/etc/"+canary+"]"):                                         ErrUnsafeDARPath,    // an absolute dars entry
	withYAML("[lib/app.dar]", "[../"+canary+".dar]"):                                       ErrUnsafeDARPath,    // a dars entry that starts outside the workspace
	withYAML("[lib/app.dar]", "[lib/../../"+canary+".dar]"):                                ErrUnsafeDARPath,    // a dars entry that climbs out after cleaning
	withYAML("[lib/app.dar]", "[\"lib\\\\"+canary+".dar\"]"):                               ErrUnsafeDARPath,    // a backslash in a dars entry
	withYAML("[lib/app.dar]", "[\"lib/\\0"+canary+".dar\"]"):                               ErrUnsafeDARPath,    // an escaped NUL, which the raw byte check cannot see
	withYAML("[lib/app.dar]", "[\"C:/"+canary+".dar\"]"):                                   ErrUnsafeDARPath,    // a Windows drive letter
}

// TestYAMLLoaderRejects checks every row of [yamlRejectCases]
// through Parse. The node-count limit, and the exact depth and alias
// boundaries, are also checked on hand-built trees by
// TestYAMLWalkLimits. For each input it checks that the result is
// exactly (nil, error), that the error is an [*Error] matching the
// row's sentinel, and that its text never contains [canary]. It
// matters because each row is a form that would otherwise load with
// a weaker meaning than the author wrote, or be smuggled past a
// later check. Not every spelling of a class has a row: the other
// tag and version forms, accepting a byte order mark, and the actAs
// spellings belong to the follow-up tests-only change.
func TestYAMLLoaderRejects(t *testing.T) {
	// in is one input; want is its sentinel.
	for in, want := range yamlRejectCases {
		// doc and err are the loader's result for in; the *Error
		// check uses a throwaway target because only its type matters.
		if doc, err := (YAMLLoader{}).Parse([]byte(in)); doc != nil || !errors.Is(err, want) || !errors.As(err, new(*Error)) || strings.Contains(err.Error(), canary) {
			t.Errorf("input %q: got (%v, %v), want nil and %v without the canary", in[:min(len(in), 60)], doc, err, want)
		}
	}
}

// darSeq builds a dars sequence node of plain string scalars, all
// on source line 7, so the checks run on hand-built nodes without
// the YAML library's decoder.
//
// paths are the entries, in order.
//
// The result is the sequence node.
func darSeq(paths ...string) *yaml.Node {
	// seq is the list; each entry below is one scalar on line 7.
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Line: 7}
	for _, p := range paths {
		seq.Content = append(seq.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: p, Line: 7})
	}
	return seq
}

// TestYAMLDARPaths checks which dars entries the loader keeps. A
// relative path that stays inside the workspace after cleaning is
// kept as written, including a name that merely starts with two
// dots. An absolute path, a path that climbs out with "..", a
// backslash, a NUL, and a Windows drive letter are refused with
// [ErrUnsafeDARPath], and the error names the entry's index and
// source line but never its text. An empty entry and a bare "."
// are left to [Validate], which already refuses them. It matters
// because the paths come from an untrusted file, and refusing them
// here fails before
// any later step reads the workspace.
func TestYAMLDARPaths(t *testing.T) {
	// ok entries must come back unchanged.
	for _, p := range []string{"lib/app.dar", "./lib/app.dar", "lib/../app.dar", "lib/..app.dar", "a/b:c.dar", "..dar"} {
		if got, err := yamlDARs(darSeq(p)); err != nil || !slices.Equal(got, []string{p}) {
			t.Errorf("entry %q: got (%v, %v), want it kept", p, got, err)
		}
	}
	// bad entries sit second, so the index in the error is 1.
	for _, p := range []string{"/lib/app.dar", "//x.dar", "..", "../app.dar", "lib/../../app.dar", "a/../..", `lib\app.dar`, "lib/a\x00.dar", "C:", "c:app.dar", "C:/app.dar"} {
		// got is the refused result, err its error, and se the
		// structured form of err.
		got, err := yamlDARs(darSeq("lib/app.dar", p))
		var se *Error
		if got != nil || !errors.Is(err, ErrUnsafeDARPath) || !errors.As(err, &se) || se.Detail != "line 7" || !strings.Contains(err.Error(), "dars[1]") || strings.Contains(err.Error(), p) {
			t.Errorf("entry %q: got (%v, %v), want nil and ErrUnsafeDARPath at dars[1], line 7, without the path", p, got, err)
		}
	}
}

// TestValidateRefusesEmptyAndDotDARPaths checks that [Validate]
// already refuses an empty dars entry and a bare "." entry with
// [ErrInvalidDAR], in a document the loader let through. It matters
// because the loader leaves these two out of its own check, and
// this shows the later check still covers them.
func TestValidateRefusesEmptyAndDotDARPaths(t *testing.T) {
	// p is one dars entry that the loader keeps and Validate refuses.
	for _, p := range []string{"", "."} {
		// doc is the loaded document for a dars list of only p.
		doc, err := (YAMLLoader{}).Parse([]byte(withYAML("[lib/app.dar]", "["+strconv.Quote(p)+"]")))
		if err != nil {
			t.Fatalf("entry %q: the loader refused it: %v", p, err)
		}
		// verr is Validate's verdict on doc, against a fresh
		// workspace directory.
		if verr := Validate(*doc, t.TempDir()); !errors.Is(verr, ErrInvalidDAR) {
			t.Errorf("entry %q: Validate gave %v, want %v", p, verr, ErrInvalidDAR)
		}
	}
}

// TestYAMLWalkLimits checks the exact boundaries of the node pass
// on hand-built trees, so the counts are exact: depth 64 passes and 65 fails, a tree of exactly
// 20,000 nodes passes and 20,001 fails, and an alias fails on
// sight without its target being read. It matters because the
// limits bound memory and recursion on hostile input, and an
// off-by-one would weaken the bound.
func TestYAMLWalkLimits(t *testing.T) {
	// leaf is one int scalar node, reused as every leaf below;
	// the walk counts visits, not distinct pointers.
	leaf := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: "1"}
	// deep is a chain of maxYAMLDepth nodes: leaf wrapped in
	// maxYAMLDepth-1 sequences, so leaf sits at depth 64.
	deep := leaf
	// d counts the wraps done so far; its value is not used.
	for d := 1; d < maxYAMLDepth; d++ {
		deep = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{deep}}
	}
	// wide is a sequence of maxYAMLNodes-1 leaves: with its own
	// node, exactly maxYAMLNodes nodes.
	wide := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: slices.Repeat([]*yaml.Node{leaf}, maxYAMLNodes-1)}
	// want maps each tree to the sentinel its walk must return:
	// deep and wide sit on the limits, and the one-level-deeper
	// and one-node-wider trees cross them.
	want := map[*yaml.Node]error{deep: nil, wide: nil, {Kind: yaml.AliasNode}: ErrAlias,
		{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{deep}}:                          ErrTooDeep,
		{Kind: yaml.SequenceNode, Tag: "!!seq", Content: append([]*yaml.Node{leaf}, wide.Content...)}: ErrTooManyNodes}
	// n is a tree; sentinel is its expected result.
	for n, sentinel := range want {
		// err is the walk's verdict with a fresh node counter.
		if err := (&yamlWalk{}).walk(n, 1, ctxArgs); !errors.Is(err, sentinel) {
			t.Errorf("walk: got %v, want %v", err, sentinel)
		}
	}
}

// TestYAMLParseRecoversPanic checks that a panic inside
// the parse work becomes [ErrUnparsable] with a nil document and
// without the panic text. It matters because an unrecovered Go
// panic exits with status 2, which cdx reserves for a missing
// prerequisite, not for a bad scenario (status 4).
func TestYAMLParseRecoversPanic(t *testing.T) {
	// doc and err are the guarded result of a step that panics.
	if doc, err := parseGuarded(func([]byte) (*Document, error) { panic(canary) }, nil); doc != nil || !errors.Is(err, ErrUnparsable) || strings.Contains(err.Error(), canary) {
		t.Fatalf("got (%v, %v), want nil and ErrUnparsable without the panic text", doc, err)
	}
}

// yamlDetailRe matches the only Detail forms a loader error may
// carry: empty, "line N" with N in base 10, or the unknown-key form
// `"key"; allowed keys here: a, b[; line N]`. In that form the quoted
// key is the one piece of input, and it has passed through
// safeio.DisplayPath and is clipped, so it cannot carry control or
// bidirectional characters; the allowed keys are a fixed list.
var yamlDetailRe = regexp.MustCompile(`^(line [0-9]+|(".*"; allowed keys here: [a-zA-Z_, ]+(; line [0-9]+)?))?$`)

// FuzzYAMLLoader feeds arbitrary bytes to the unguarded parseYAML,
// so a panic is a test failure rather than a recovered error. For
// each input it checks that exactly one of a document or an error
// comes back, and that every error is an [*Error] whose Detail is
// empty or "line N", so no input text can leak into an error. The
// seeds are okYAML and every [yamlRejectCases] input of at most 4
// KiB; larger inputs stay table rows. Without -fuzz, go test runs
// only the seeds. It matters because the loader reads untrusted
// files, and a crash or a leaked value there is a security bug.
func FuzzYAMLLoader(f *testing.F) {
	f.Add([]byte(okYAML))
	// in is one table input, used as a seed when it is small.
	for in := range yamlRejectCases {
		if len(in) <= 4<<10 {
			f.Add([]byte(in))
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		// doc and err are the unguarded result for data.
		doc, err := parseYAML(data)
		// se receives the structured error for errors.As.
		var se *Error
		if (doc == nil) == (err == nil) || err != nil && (!errors.As(err, &se) || !yamlDetailRe.MatchString(se.Detail)) {
			t.Fatalf("got (%v, %v), want exactly one of a document or an *Error with an empty or line detail", doc, err)
		}
	})
}
