// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package prepared

// decode.go: the fail-closed decoder for Canton 3.7.4 PreparedTransaction payloads (#68).
//
// Design (M3 plan section 4.1, H-1):
//   - Input is the base64 "preparedTransaction" text of a prepare response, or its binary bytes.
//     Size caps are checked before any decoding (ErrTooLarge, "prepared transaction too large").
//   - Binary protobuf only: proto.UnmarshalOptions with an explicit RecursionLimit (100). No JSON
//     or text protobuf decoding, and unknown fields are never discarded.
//   - After Unmarshal, every message reachable from the root is walked with protoreflect; any
//     unknown field (which also covers an unknown oneof arm) or unknown enum number is an error.
//   - The hashing scheme is an explicit input: V2 and V3 are accepted; UNSPECIFIED (0), the
//     reserved 1, V4 and any other number are rejected.
//   - The transaction is a flat node table with string-id references, so the proto recursion
//     limit does not bound the tree. validateGraph enforces caps (nodes, roots, children per node,
//     depth), unique ids, resolvable references, exactly one parent per node (no DAG, no cycle,
//     no shared subtree) and no orphan. Any violation returns an error and no tree at all.
//   - The decoder returns data and never prints. Render sanitizes every untrusted string through
//     internal/sanitize and says "decoded, hash not verified": the preparedTransactionHash is NOT
//     verified in v0.1.0.

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/spinnaker-wind/canton-dx/internal/partyid"
	ledgerv2 "github.com/spinnaker-wind/canton-dx/internal/prepared/pb/com/daml/ledger/api/v2"
	"github.com/spinnaker-wind/canton-dx/internal/prepared/pb/com/daml/ledger/api/v2/interactive"
	txv1 "github.com/spinnaker-wind/canton-dx/internal/prepared/pb/com/daml/ledger/api/v2/interactive/transaction/v1"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

// Hard caps. Each has tests at the cap and at cap+1.
const (
	// MaxEncodedLen caps the base64 text. It equals the JSON Ledger API client's response body cap
	// (internal/ledger maxBody, 1 MiB): a prepared transaction cannot be larger than the response
	// that carries it.
	MaxEncodedLen = 1 << 20
	// MaxBinaryLen is the largest binary payload MaxEncodedLen base64 characters can encode.
	MaxBinaryLen = MaxEncodedLen / 4 * 3
	// RecursionLimit bounds protobuf message nesting during Unmarshal (Value is recursive).
	RecursionLimit = 100
	// MaxNodes caps the node table, MaxRoots the roots list, MaxChildren the children of one node.
	MaxNodes    = 10000
	MaxRoots    = 1000
	MaxChildren = 1000
	// MaxDepth caps the depth of the node tree walk (a root has depth 1).
	MaxDepth = 100
	// Status is printed with every decoded tree.
	Status = "decoded, hash not verified"
)

// ErrTooLarge is returned before any decoding when the input exceeds the size cap.
var ErrTooLarge = errors.New("prepared transaction too large")

// allowedVersions is the allowlist for DamlTransaction.version and each node's lf_version.
// Anything else (including "2.dev" and an empty string) is rejected.
var allowedVersions = map[string]bool{"2.1": true, "2.2": true}

// Tree is a decoded, validated prepared transaction. Strings are raw (unsanitized) data;
// use Render for output.
type Tree struct {
	HashingScheme      string
	TransactionVersion string
	CommandID          string
	ActAs              []string // sorted
	Roots              []*Node  // transaction order
}

// Node is one decoded node. Party lists are sorted; Children keep transaction order.
type Node struct {
	ID              string
	Kind            string // create | exercise | fetch | rollback | query_by_key
	LFVersion       string
	ContractID      string
	PackageName     string
	TemplateID      string // package_id:module:entity
	InterfaceID     string
	Choice          string
	Consuming       bool
	Signatories     []string
	Stakeholders    []string
	ActingParties   []string
	ChoiceObservers []string
	KeyMaintainers  []string
	InRollback      bool // inside a Rollback subtree: not a committed effect
	ByKey           bool // Fetch or Exercise resolved its contract by key (fetchByKey, exerciseByKey)
	QueryExhaustive bool // QueryByKey exhaustive flag (true when lookup did not stop early at a cap)
	QueryFound      bool // QueryByKey result is non-empty (positive lookup)
	Children        []*Node
}

// ParseHashingScheme maps the JSON enum name to the scheme, accepting only V2 and V3.
func ParseHashingScheme(s string) (interactive.HashingSchemeVersion, error) {
	switch s {
	case "HASHING_SCHEME_VERSION_V2":
		return interactive.HashingSchemeVersion_HASHING_SCHEME_VERSION_V2, nil
	case "HASHING_SCHEME_VERSION_V3":
		return interactive.HashingSchemeVersion_HASHING_SCHEME_VERSION_V3, nil
	}
	return 0, fmt.Errorf("unsupported hashing scheme version %q (only V2 and V3)", sanitize.String(s))
}

func checkScheme(v interactive.HashingSchemeVersion) error {
	switch v {
	case interactive.HashingSchemeVersion_HASHING_SCHEME_VERSION_V2, interactive.HashingSchemeVersion_HASHING_SCHEME_VERSION_V3:
		return nil
	}
	return fmt.Errorf("unsupported hashing scheme version %d (only V2 and V3)", int32(v))
}

// DecodeBase64 checks the encoded length, decodes standard base64 strictly and calls Decode.
func DecodeBase64(s string, scheme interactive.HashingSchemeVersion) (*Tree, error) {
	if len(s) > MaxEncodedLen {
		return nil, ErrTooLarge
	}
	b, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil {
		return nil, errors.New("prepared transaction is not valid base64")
	}
	return Decode(b, scheme)
}

// Decode decodes and validates a binary PreparedTransaction. On any error it returns nil.
func Decode(b []byte, scheme interactive.HashingSchemeVersion) (*Tree, error) {
	if err := checkScheme(scheme); err != nil {
		return nil, err
	}
	if len(b) > MaxBinaryLen {
		return nil, ErrTooLarge
	}
	var pt interactive.PreparedTransaction
	if err := (proto.UnmarshalOptions{RecursionLimit: RecursionLimit}).Unmarshal(b, &pt); err != nil {
		return nil, fmt.Errorf("prepared transaction: protobuf decode failed: %w", err)
	}
	if err := rejectUnknown(pt.ProtoReflect(), 0); err != nil {
		return nil, err
	}
	t, err := build(&pt, scheme)
	if err != nil {
		return nil, err
	}
	t.HashingScheme = scheme.String()
	return t, nil
}

// rejectUnknown walks every set field of m; unknown fields and unknown enum numbers are errors.
func rejectUnknown(m protoreflect.Message, depth int) error {
	if depth > RecursionLimit {
		return errors.New("prepared transaction: message nesting too deep")
	}
	name := m.Descriptor().FullName()
	if len(m.GetUnknown()) > 0 {
		return fmt.Errorf("prepared transaction: unknown field in %s", name)
	}
	var err error
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		err = checkField(fd, v, depth)
		return err == nil
	})
	return err
}

func checkField(fd protoreflect.FieldDescriptor, v protoreflect.Value, depth int) error {
	one := func(x protoreflect.Value) error {
		switch fd.Kind() {
		case protoreflect.MessageKind, protoreflect.GroupKind:
			return rejectUnknown(x.Message(), depth+1)
		case protoreflect.EnumKind:
			if fd.Enum().Values().ByNumber(x.Enum()) == nil {
				return fmt.Errorf("prepared transaction: unknown enum value %d in %s", int32(x.Enum()), fd.FullName())
			}
		}
		return nil
	}
	switch {
	case fd.IsList():
		l := v.List()
		for i := 0; i < l.Len(); i++ {
			if err := one(l.Get(i)); err != nil {
				return err
			}
		}
		return nil
	case fd.IsMap():
		var err error
		v.Map().Range(func(_ protoreflect.MapKey, x protoreflect.Value) bool {
			if fd.MapValue().Kind() == protoreflect.MessageKind {
				err = rejectUnknown(x.Message(), depth+1)
			}
			return err == nil
		})
		return err
	}
	return one(v)
}

type rawNode struct {
	id       string
	v1       *txv1.Node
	children []string
	rollback bool
}

// versionAllowed reports whether a DamlTransaction.version or a node
// lf_version is accepted for this hashing scheme.
//
// 2.1 and 2.2 are accepted under both V2 and V3. Canton 3.7.4 labels a
// hashing-scheme V3 prepared transaction that carries contract keys with
// the major version "2" on the transaction and on each node. That payload
// uses the same transaction/v1 protobuf already decoded for 2.1 and 2.2;
// the key field is already read into KeyMaintainers, and unknown fields
// are still rejected. "2" is accepted only under hashing scheme V3,
// because the participant refuses to prepare a keyed node under V2.
// Every other label, including "2" under V2, "2.dev" and the empty
// string, stays rejected.
func versionAllowed(v string, scheme interactive.HashingSchemeVersion) bool {
	if allowedVersions[v] {
		return true
	}
	return v == "2" && scheme == interactive.HashingSchemeVersion_HASHING_SCHEME_VERSION_V3
}

func build(pt *interactive.PreparedTransaction, scheme interactive.HashingSchemeVersion) (*Tree, error) {
	tx, md := pt.GetTransaction(), pt.GetMetadata()
	if tx == nil {
		return nil, errors.New("prepared transaction: missing transaction")
	}
	if md == nil || md.GetSubmitterInfo() == nil || len(md.GetSubmitterInfo().GetActAs()) == 0 {
		return nil, errors.New("prepared transaction: missing metadata or submitter act_as")
	}
	if !versionAllowed(tx.GetVersion(), scheme) {
		return nil, fmt.Errorf("prepared transaction: unsupported transaction version %q", sanitize.String(tx.GetVersion()))
	}
	nodes, roots := tx.GetNodes(), tx.GetRoots()
	switch {
	case len(nodes) == 0:
		return nil, errors.New("prepared transaction: no nodes")
	case len(nodes) > MaxNodes:
		return nil, fmt.Errorf("prepared transaction: %d nodes exceeds the cap of %d", len(nodes), MaxNodes)
	case len(roots) == 0:
		return nil, errors.New("prepared transaction: no roots")
	case len(roots) > MaxRoots:
		return nil, fmt.Errorf("prepared transaction: %d roots exceeds the cap of %d", len(roots), MaxRoots)
	}
	table := make(map[string]*rawNode, len(nodes))
	for _, n := range nodes {
		id := n.GetNodeId()
		if id == "" {
			return nil, errors.New("prepared transaction: node with an empty node_id")
		}
		if _, dup := table[id]; dup {
			return nil, fmt.Errorf("prepared transaction: duplicate node_id %q", sanitize.String(id))
		}
		v1 := n.GetV1()
		if v1 == nil || v1.GetNodeType() == nil {
			return nil, fmt.Errorf("prepared transaction: node %q has no known node type", sanitize.String(id))
		}
		rn := &rawNode{id: id, v1: v1}
		switch {
		case v1.GetExercise() != nil:
			rn.children = v1.GetExercise().GetChildren()
			if len(v1.GetExercise().GetExternalCallResults()) > 0 {
				return nil, fmt.Errorf("prepared transaction: node %q carries external_call_results (V4 only)", sanitize.String(id))
			}
		case v1.GetRollback() != nil:
			rn.children, rn.rollback = v1.GetRollback().GetChildren(), true
			if len(rn.children) == 0 {
				return nil, fmt.Errorf("prepared transaction: rollback node %q has no children", sanitize.String(id))
			}
		}
		if len(rn.children) > MaxChildren {
			return nil, fmt.Errorf("prepared transaction: node %q has %d children, cap %d", sanitize.String(id), len(rn.children), MaxChildren)
		}
		table[id] = rn
	}
	// Iterative walk from the roots. Every id must resolve and be referenced exactly once
	// (roots count as references); a second reference means a DAG, a shared subtree or a cycle.
	seen := make(map[string]bool, len(nodes))
	type frame struct {
		id         string
		depth      int
		inRollback bool
		attach     *[]*Node
	}
	t := &Tree{TransactionVersion: tx.GetVersion(), CommandID: md.GetSubmitterInfo().GetCommandId(), ActAs: sorted(md.GetSubmitterInfo().GetActAs())}
	// The submitter's act_as parties are party identifiers too; a
	// malformed entry refuses the payload (decode error, no tree).
	for _, a := range t.ActAs {
		if !partyid.Valid(a) {
			return nil, fmt.Errorf("prepared transaction: submitter act_as contains an invalid party (%s)", partyid.Problem(a))
		}
	}
	stack := make([]frame, 0, len(roots))
	for i := len(roots) - 1; i >= 0; i-- {
		stack = append(stack, frame{id: roots[i], depth: 1})
	}
	// Children are pushed in reverse so they are visited, and attached, in transaction order.
	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		rn, ok := table[f.id]
		if !ok {
			return nil, fmt.Errorf("prepared transaction: reference to unknown node_id %q", sanitize.String(f.id))
		}
		if seen[f.id] {
			return nil, fmt.Errorf("prepared transaction: node_id %q is referenced more than once (cycle or shared subtree)", sanitize.String(f.id))
		}
		seen[f.id] = true
		if f.depth > MaxDepth {
			return nil, fmt.Errorf("prepared transaction: tree depth exceeds the cap of %d", MaxDepth)
		}
		n, err := convert(rn, f.inRollback, scheme)
		if err != nil {
			return nil, err
		}
		if f.attach == nil {
			t.Roots = append(t.Roots, n)
		} else {
			*f.attach = append(*f.attach, n)
		}
		for i := len(rn.children) - 1; i >= 0; i-- {
			stack = append(stack, frame{id: rn.children[i], depth: f.depth + 1, inRollback: f.inRollback || rn.rollback, attach: &n.Children})
		}
	}
	if len(seen) != len(table) {
		return nil, fmt.Errorf("prepared transaction: %d node(s) not reachable from the roots", len(table)-len(seen))
	}
	return t, nil
}

func sorted(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

func ident(id *ledgerv2.Identifier) string {
	if id == nil {
		return ""
	}
	return id.GetPackageId() + ":" + id.GetModuleName() + ":" + id.GetEntityName()
}

func need(ok bool, id, what string) error {
	if ok {
		return nil
	}
	return fmt.Errorf("prepared transaction: node %q is missing required %s", sanitize.String(id), what)
}

func convert(rn *rawNode, inRollback bool, scheme interactive.HashingSchemeVersion) (*Node, error) {
	n := &Node{ID: rn.id, InRollback: inRollback, Children: []*Node{}}
	var errs []error
	checkVersion := func(v string) {
		if !versionAllowed(v, scheme) {
			errs = append(errs, fmt.Errorf("prepared transaction: node %q has unsupported lf_version %q", sanitize.String(rn.id), sanitize.String(v)))
		}
	}
	switch x := rn.v1.GetNodeType().(type) {
	case *txv1.Node_Create:
		c := x.Create
		n.Kind, n.LFVersion, n.ContractID, n.PackageName, n.TemplateID = "create", c.GetLfVersion(), c.GetContractId(), c.GetPackageName(), ident(c.GetTemplateId())
		n.Signatories, n.Stakeholders = sorted(c.GetSignatories()), sorted(c.GetStakeholders())
		n.KeyMaintainers = sorted(c.GetKey().GetMaintainers())
		checkVersion(n.LFVersion)
		errs = append(errs, need(c.GetTemplateId() != nil, rn.id, "template_id"), need(len(n.Signatories) > 0, rn.id, "signatories"), need(len(n.Stakeholders) > 0, rn.id, "stakeholders"))
		if c.GetKey() != nil {
			errs = append(errs, need(len(n.KeyMaintainers) > 0, rn.id, "key maintainers"))
		}
	case *txv1.Node_Exercise:
		e := x.Exercise
		n.Kind, n.LFVersion, n.ContractID, n.PackageName, n.TemplateID = "exercise", e.GetLfVersion(), e.GetContractId(), e.GetPackageName(), ident(e.GetTemplateId())
		n.InterfaceID, n.Choice, n.Consuming = ident(e.GetInterfaceId()), e.GetChoiceId(), e.GetConsuming()
		n.Signatories, n.Stakeholders, n.ActingParties, n.ChoiceObservers = sorted(e.GetSignatories()), sorted(e.GetStakeholders()), sorted(e.GetActingParties()), sorted(e.GetChoiceObservers())
		n.KeyMaintainers = sorted(e.GetKey().GetMaintainers())
		n.ByKey = e.GetByKey()
		checkVersion(n.LFVersion)
		errs = append(errs, need(e.GetTemplateId() != nil, rn.id, "template_id"), need(n.Choice != "", rn.id, "choice_id"), need(len(n.Signatories) > 0, rn.id, "signatories"), need(len(n.Stakeholders) > 0, rn.id, "stakeholders"), need(len(n.ActingParties) > 0, rn.id, "acting_parties"))
		if e.GetKey() != nil {
			errs = append(errs, need(len(n.KeyMaintainers) > 0, rn.id, "key maintainers"))
		}
	case *txv1.Node_Fetch:
		f := x.Fetch
		n.Kind, n.LFVersion, n.ContractID, n.PackageName, n.TemplateID = "fetch", f.GetLfVersion(), f.GetContractId(), f.GetPackageName(), ident(f.GetTemplateId())
		n.InterfaceID = ident(f.GetInterfaceId())
		n.Signatories, n.Stakeholders, n.ActingParties = sorted(f.GetSignatories()), sorted(f.GetStakeholders()), sorted(f.GetActingParties())
		n.KeyMaintainers = sorted(f.GetKey().GetMaintainers())
		n.ByKey = f.GetByKey()
		checkVersion(n.LFVersion)
		errs = append(errs, need(f.GetTemplateId() != nil, rn.id, "template_id"), need(len(n.Signatories) > 0, rn.id, "signatories"), need(len(n.Stakeholders) > 0, rn.id, "stakeholders"), need(len(n.ActingParties) > 0, rn.id, "acting_parties"))
		if f.GetKey() != nil {
			errs = append(errs, need(len(n.KeyMaintainers) > 0, rn.id, "key maintainers"))
		}
	case *txv1.Node_Rollback:
		n.Kind = "rollback"
	case *txv1.Node_QueryByKey:
		q := x.QueryByKey
		n.Kind, n.LFVersion, n.PackageName, n.TemplateID = "query_by_key", q.GetLfVersion(), q.GetPackageName(), ident(q.GetTemplateId())
		n.KeyMaintainers = sorted(q.GetKey().GetMaintainers())
		n.QueryExhaustive = q.GetExhaustive()
		n.QueryFound = len(q.GetResult()) > 0
		checkVersion(n.LFVersion)
		errs = append(errs, need(q.GetTemplateId() != nil, rn.id, "template_id"), need(q.GetKey() != nil, rn.id, "key"))
		if q.GetKey() != nil {
			errs = append(errs, need(len(n.KeyMaintainers) > 0, rn.id, "key maintainers"))
		}
	default:
		return nil, fmt.Errorf("prepared transaction: node %q has an unknown node type", sanitize.String(rn.id))
	}
	// Every party named by the node must be an acceptable Daml-LF party
	// identifier (see internal/partyid, pinned to Canton 3.7.4). This
	// covers signatories and stakeholders on Create, Exercise and Fetch
	// (contract observers are the stakeholders that are not signatories),
	// acting parties, choice observers, and key maintainers on Create,
	// Exercise, Fetch and QueryByKey, including nodes inside a rollback.
	// A malformed party refuses the whole payload, so the transaction is
	// reported unavailable and evaluation is inconclusive; it can never
	// produce a PASS. Empty and whitespace-only key maintainers keep the
	// older "empty key maintainer" wording.
	lists := []struct {
		field string
		vals  []string
	}{
		{"signatory", n.Signatories},
		{"stakeholder", n.Stakeholders},
		{"acting party", n.ActingParties},
		{"choice observer", n.ChoiceObservers},
	}
	for _, l := range lists {
		for _, v := range l.vals {
			if !partyid.Valid(v) {
				errs = append(errs, fmt.Errorf("prepared transaction: node %q has an invalid %s (%s)", sanitize.String(rn.id), l.field, partyid.Problem(v)))
				break
			}
		}
	}
	for _, m := range n.KeyMaintainers {
		// strings.TrimSpace also treats tabs, newlines and Unicode
		// spaces such as NBSP as blank, which keeps the older wording
		// for every maintainer the previous check rejected.
		if partyid.Blank(m) || strings.TrimSpace(m) == "" {
			errs = append(errs, fmt.Errorf("prepared transaction: node %q has an empty key maintainer (maintainer names must not be empty or whitespace only)", sanitize.String(rn.id)))
			break
		}
		if !partyid.Valid(m) {
			errs = append(errs, fmt.Errorf("prepared transaction: node %q has an invalid key maintainer (%s)", sanitize.String(rn.id), partyid.Problem(m)))
			break
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return n, nil
}

// Render writes a deterministic, sanitized text view of t. Every untrusted string passes
// through sanitize.String. The first line always states that the hash was not verified.
func Render(w io.Writer, t *Tree) error {
	var b strings.Builder
	s := sanitize.String
	list := func(xs []string) string {
		out := make([]string, len(xs))
		for i, x := range xs {
			out[i] = s(x)
		}
		return "[" + strings.Join(out, ", ") + "]"
	}
	fmt.Fprintf(&b, "prepared transaction: %s\n", Status)
	fmt.Fprintf(&b, "hashing scheme: %s\ntransaction version: %s\ncommand id: %s\nact as: %s\n", s(t.HashingScheme), s(t.TransactionVersion), s(t.CommandID), list(t.ActAs))
	var walk func(n *Node, indent string)
	walk = func(n *Node, indent string) {
		fmt.Fprintf(&b, "%s- %s %s", indent, n.Kind, s(n.ID))
		if n.TemplateID != "" {
			fmt.Fprintf(&b, " template=%s", s(n.TemplateID))
		}
		if n.InterfaceID != "" {
			fmt.Fprintf(&b, " interface=%s", s(n.InterfaceID))
		}
		if n.Choice != "" {
			fmt.Fprintf(&b, " choice=%s consuming=%t", s(n.Choice), n.Consuming)
		}
		if n.ContractID != "" {
			fmt.Fprintf(&b, " contract=%s", s(n.ContractID))
		}
		if n.InRollback {
			b.WriteString(" rolled-back")
		}
		b.WriteString("\n")
		for _, f := range []struct {
			k string
			v []string
		}{{"signatories", n.Signatories}, {"stakeholders", n.Stakeholders}, {"acting parties", n.ActingParties}, {"choice observers", n.ChoiceObservers}, {"key maintainers", n.KeyMaintainers}} {
			if len(f.v) > 0 {
				fmt.Fprintf(&b, "%s    %s: %s\n", indent, f.k, list(f.v))
			}
		}
		for _, c := range n.Children {
			walk(c, indent+"  ")
		}
	}
	for _, r := range t.Roots {
		walk(r, "")
	}
	_, err := io.WriteString(w, b.String())
	return err
}
