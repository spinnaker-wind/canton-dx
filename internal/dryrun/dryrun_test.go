// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package dryrun

// dryrun_test.go: unit tests for the dry-run engine with fake ledgers and
// the real S0 3.7.4 prepare fixtures. What these tests CANNOT prove (only
// a real sandbox can; the live dry-run-check step of the sdk CI job, slice S9, does): that the participant accepts the
// request built here, that DefaultUserID works for prepare on the auth-off
// sandbox, and that two real prepares give equal normalized trees.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
)

// fakeLedger is a dryrun.Ledger whose answers the test sets.
type fakeLedger struct {
	ends     []int64 // successive LedgerEnd answers
	endErr   error
	sync     string
	syncErr  error
	prep     *ledger.PreparedSubmission
	prepErr  error
	gotReq   ledger.PrepareRequest
	prepares int
}

func (f *fakeLedger) LedgerEnd(context.Context) (int64, error) {
	if f.endErr != nil {
		return 0, f.endErr
	}
	v := f.ends[0]
	if len(f.ends) > 1 {
		f.ends = f.ends[1:]
	}
	return v, nil
}

func (f *fakeLedger) ConnectedSynchronizer(context.Context, string) (string, error) {
	return f.sync, f.syncErr
}

func (f *fakeLedger) PrepareSubmission(_ context.Context, r ledger.PrepareRequest) (*ledger.PreparedSubmission, error) {
	f.prepares++
	f.gotReq = r
	return f.prep, f.prepErr
}

// fixture returns the decoded prepared transaction of a real S0 response.
func fixture(t *testing.T, name string) (*ledger.PreparedSubmission, json.RawMessage) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "prepared", "testdata", "real", "sdk-3.7.4", name))
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		PreparedTransaction string          `json:"preparedTransaction"`
		CostEstimation      json.RawMessage `json:"costEstimation"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	tx, err := base64.StdEncoding.DecodeString(r.PreparedTransaction)
	if err != nil {
		t.Fatal(err)
	}
	return &ledger.PreparedSubmission{Transaction: tx, HashingSchemeVersion: ledger.HashingSchemeV2, CostEstimation: r.CostEstimation}, r.CostEstimation
}

func TestGrammar(t *testing.T) {
	pkg := strings.Repeat("ab", 32)
	for _, ok := range []string{"#app:Main:Note", "#c01-create-observers:C01:ObservedNote", pkg + ":Finance.Iou:Iou", "#a_b:M._x:T1"} {
		if !ValidTemplateID(ok) {
			t.Errorf("ValidTemplateID(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "Main:Note", "#app:Main", "#app:Main:Note:X", "#app:Main.:Note", "#-app:M:T", "#app--x:M:T", "#app-:M:T", strings.Repeat("A", 63) + ":M:T",
		"#app:Ma in:Note", "#app:Main:No\"te", "#app:Main:Note\n", "#app:1Main:Note", "#app:M:" + strings.Repeat("a", MaxNameBytes+1), "#app:Main:N\u00e9"} {
		if ValidTemplateID(bad) {
			t.Errorf("ValidTemplateID(%q) = true", bad)
		}
	}
	v1 := "00" + strings.Repeat("11", 32)
	for _, ok := range []string{v1, v1 + "ca1112", "01ab", "01" + strings.Repeat("0f", 40)} {
		if !ValidContractID(ok) {
			t.Errorf("ValidContractID(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "00", "00" + strings.Repeat("11", 31), "02" + strings.Repeat("11", 32), v1 + "1", strings.ToUpper("00" + strings.Repeat("ab", 32)), v1 + "zz", "01", "01" + strings.Repeat("ab", 256), v1 + "\"}"} {
		if ValidContractID(bad) {
			t.Errorf("ValidContractID(%q) = true", bad)
		}
	}
	for _, ok := range []string{"Transfer", "Archive", "_x", "a1_B"} {
		if !ValidChoice(ok) {
			t.Errorf("ValidChoice(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "1x", "a-b", "a.b", "a b", "a\"", strings.Repeat("a", MaxNameBytes+1)} {
		if ValidChoice(bad) {
			t.Errorf("ValidChoice(%q) = true", bad)
		}
	}
	for _, ok := range []string{"Alice", "Bank-1", "a_b"} {
		if !ValidPartyName(ok) {
			t.Errorf("ValidPartyName(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "1a", "-a", "a b", "a::b", "a.b", strings.Repeat("a", MaxPartyNameBytes+1)} {
		if ValidPartyName(bad) {
			t.Errorf("ValidPartyName(%q) = true", bad)
		}
	}
}

func TestParseArgs(t *testing.T) {
	m, err := ParseArgs([]byte(` {"owner":"$Alice","n":12345678901234567890.5,"l":[1,{"a":null}]} `))
	if err != nil {
		t.Fatal(err)
	}
	if n, ok := m["n"].(json.Number); !ok || n.String() != "12345678901234567890.5" {
		t.Errorf("number not kept exactly: %#v", m["n"])
	}
	deep := strings.Repeat("[", MaxArgsDepth) + strings.Repeat("]", MaxArgsDepth)
	okDeep := "{\"a\":" + strings.Repeat("[", MaxArgsDepth-1) + strings.Repeat("]", MaxArgsDepth-1) + "}"
	if _, err := ParseArgs([]byte(okDeep)); err != nil {
		t.Errorf("depth at cap refused: %v", err)
	}
	for name, in := range map[string]string{
		"not object": "[1]", "scalar": "1", "two values": "{} {}", "dup key": `{"a":1,"a":2}`, "nested dup": `{"x":{"b":1,"b":1}}`,
		"bad json": "{", "trailing comma": `{"a":1,}`, "invalid utf8": "{\"a\":\"\xff\"}", "too deep": "{\"a\":" + deep + "}", "empty": "",
		"too big": "{\"a\":\"" + strings.Repeat("x", MaxArgsBytes) + "\"}",
	} {
		if _, err := ParseArgs([]byte(in)); !errors.Is(err, ErrInput) {
			t.Errorf("%s: err = %v, want ErrInput", name, err)
		}
	}
}

func TestLoadArgsUsesConfinedRead(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.json"), []byte(`{"k":"v"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var gotRoot, gotRel string
	var gotMax int64
	read := func(root, rel string, max int64) ([]byte, error) {
		gotRoot, gotRel, gotMax = root, rel, max
		return safeio.ReadFile(root, rel, max)
	}
	m, err := LoadArgs("@a.json", dir, read)
	if err != nil || m["k"] != "v" || gotRoot != dir || gotRel != "a.json" || gotMax != MaxArgsBytes {
		t.Fatalf("LoadArgs = %v, %v (root %q rel %q max %d)", m, err, gotRoot, gotRel, gotMax)
	}
	// The real safeio read refuses escapes and missing files as input errors.
	for _, v := range []string{"@../a.json", "@/etc/passwd", "@missing.json", "@-x"} {
		if _, err := LoadArgs(v, dir, nil); !errors.Is(err, ErrInput) {
			t.Errorf("LoadArgs(%q) err = %v, want ErrInput", v, err)
		}
	}
	if err := os.Symlink("/etc/hostname", filepath.Join(dir, "link.json")); err == nil {
		if _, err := LoadArgs("@link.json", dir, nil); !errors.Is(err, ErrInput) {
			t.Errorf("symlink escape: err = %v, want ErrInput", err)
		}
	}
	if m, err := LoadArgs("", dir, nil); err != nil || len(m) != 0 {
		t.Errorf("empty --args = %v, %v; want {}", m, err)
	}
}

func TestPartyTokensAndSubstitution(t *testing.T) {
	v, _ := ParseArgs([]byte(`{"o":"$Alice","l":["$Bob","plain"],"n":{"x":"$Alice"}}`))
	names, err := PartyTokens(v)
	if err != nil || strings.Join(names, ",") == "" {
		t.Fatalf("PartyTokens = %v, %v", names, err)
	}
	out, err := SubstituteParties(v, map[string]string{"Alice": "A::1", "Bob": "B::2"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(out)
	if string(b) != `{"l":["B::2","plain"],"n":{"x":"A::1"},"o":"A::1"}` {
		t.Errorf("substituted = %s", b)
	}
	if _, err := SubstituteParties(v, map[string]string{"Alice": "A::1"}); !errors.Is(err, ErrInput) {
		t.Errorf("undeclared party: err = %v", err)
	}
	bad, _ := ParseArgs([]byte(`{"o":"$not a party"}`))
	if _, err := PartyTokens(bad); !errors.Is(err, ErrInput) {
		t.Errorf("bad $ token: err = %v", err)
	}
}

func TestCommandTypedEncoding(t *testing.T) {
	c, err := NewCreate("#app:Main:Note", map[string]any{"body": "a\"b\\c\u0001</x>"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := c.Encode()
	if err != nil {
		t.Fatal(err)
	}
	// Quotes, backslashes and control characters are escaped by encoding/json.
	want := `{"CreateCommand":{"templateId":"#app:Main:Note","createArguments":{"body":"a\"b\\c\u0001\u003c/x\u003e"}}}`
	if string(raw) != want {
		t.Errorf("Encode = %s\nwant      %s", raw, want)
	}
	cid := "00" + strings.Repeat("ab", 32)
	e, err := NewExercise("", cid, "Archive", nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = e.Encode()
	if string(raw) != `{"ExerciseCommand":{"contractId":"`+cid+`","choice":"Archive","choiceArgument":{}}}` {
		t.Errorf("exercise Encode = %s", raw)
	}
	for _, bad := range []func() error{
		func() error { _, err := NewCreate("Main:Note", nil); return err },
		func() error { _, err := NewCreate("#app:Main:Note\",\"x\":\"", nil); return err },
		func() error { _, err := NewExercise("", "zz", "Archive", nil); return err },
		func() error { _, err := NewExercise("", cid, "Ar\"chive", nil); return err },
		func() error { _, err := NewExercise("bad", cid, "Archive", nil); return err },
		func() error { _, err := (Command{Kind: KindCreate, TemplateID: "x"}).Encode(); return err },
		func() error { _, err := (Command{}).Encode(); return err },
	} {
		if err := bad(); !errors.Is(err, ErrInput) {
			t.Errorf("bad command: err = %v, want ErrInput", err)
		}
	}
}

func TestReencode(t *testing.T) {
	cid := "00" + strings.Repeat("ab", 32)
	c, err := Reencode(json.RawMessage(`{"ExerciseCommand":{"templateId":"#app:Main:Note","contractId":"` + cid + `","choice":"Archive","choiceArgument":null}}`))
	if err != nil || c.Kind != KindExercise || string(c.Arguments) != "{}" {
		t.Fatalf("Reencode = %+v, %v", c, err)
	}
	for _, bad := range []string{
		`{"CreateCommand":{"templateId":"#app:Main:Note","createArguments":{}},"ExerciseCommand":{"contractId":"x","choice":"C"}}`,
		`{"CreateCommand":{"templateId":"#app:Main:Note","createArguments":{},"extra":1}}`,
		`{"CreateCommand":{"templateId":"Main:Note","createArguments":{}}}`,
		`{"ExerciseCommand":{"contractId":"nothex","choice":"Archive","choiceArgument":{}}}`,
		`{}`, `{"CreateCommand":{"templateId":"#a:M:T","createArguments":{}}} {}`,
	} {
		if _, err := Reencode(json.RawMessage(bad)); !errors.Is(err, ErrInput) {
			t.Errorf("Reencode(%s) err = %v, want ErrInput", bad, err)
		}
	}
}

func createCmd(t *testing.T) Command {
	c, err := NewCreate("#m0-smoke-main:Smoke:Note", map[string]any{"owner": "A"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestBuildRequest(t *testing.T) {
	f := &fakeLedger{sync: "sandbox::1220ab"}
	req, err := BuildRequest(context.Background(), f, "cmd-1", []string{"A::1"}, createCmd(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	if req.SynchronizerID != "sandbox::1220ab" || req.UserID != ledger.DefaultUserID || len(req.Commands) != 1 || req.PackageIDSelectionPreference == nil {
		t.Errorf("request = %+v", req)
	}
	f.syncErr = errors.New("ledger: connected synchronizers: want exactly 1 synchronizer id, got 0")
	if _, err := BuildRequest(context.Background(), f, "c", []string{"A"}, createCmd(t), nil); !errors.Is(err, ErrEnvironment) {
		t.Errorf("sync failure err = %v", err)
	}
	if _, err := BuildRequest(context.Background(), f, "c", nil, createCmd(t), nil); !errors.Is(err, ErrInput) {
		t.Errorf("no actAs err = %v", err)
	}
}

func TestPrepareLedgerEndBracket(t *testing.T) {
	ps, _ := fixture(t, "single-actas-v2.response.json")
	ctx := context.Background()
	// Interpretable, ledger end unchanged.
	f := &fakeLedger{ends: []int64{17, 17}, prep: ps}
	a, err := Prepare(ctx, f, ledger.PrepareRequest{})
	if err != nil || a.Outcome != OutcomeInterpretable || a.Tree == nil || a.LedgerEndBefore != 17 || a.LedgerEndAfter != 17 {
		t.Fatalf("Prepare = %+v, %v", a, err)
	}
	// Moved after an interpretable answer: refused.
	f = &fakeLedger{ends: []int64{17, 18}, prep: ps}
	if _, err := Prepare(ctx, f, ledger.PrepareRequest{}); !errors.Is(err, ErrLedgerEndMoved) || !errors.Is(err, ErrEnvironment) {
		t.Errorf("moved: err = %v", err)
	}
	// Moved after a rejection: still refused (the check runs after every call).
	f = &fakeLedger{ends: []int64{5, 6}, prepErr: &ledger.StatusError{Status: 400, Code: "DAML_AUTHORIZATION_ERROR"}}
	if _, err := Prepare(ctx, f, ledger.PrepareRequest{}); !errors.Is(err, ErrLedgerEndMoved) {
		t.Errorf("moved after rejection: err = %v", err)
	}
	// Ledger-end read failure is environment.
	f = &fakeLedger{endErr: errors.New("ledger: GET /v2/state/ledger-end: HTTP 503")}
	if _, err := Prepare(ctx, f, ledger.PrepareRequest{}); !errors.Is(err, ErrEnvironment) || f.prepares != 0 {
		t.Errorf("end failure: err = %v, prepares %d", err, f.prepares)
	}
}

func TestPrepareClassification(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		err      error
		rejected bool
	}{
		{&ledger.StatusError{Status: 400, Code: "DAML_AUTHORIZATION_ERROR"}, true},
		{&ledger.StatusError{Status: 400, Code: "COMMAND_PREPROCESSING_FAILED"}, true},
		{&ledger.StatusError{Status: 404, Code: "CONTRACT_NOT_FOUND"}, true},
		// S9 (independent security review #329 LOW-1): a 409 with a code outside the closed list
		// is a transient or format answer, not a decision about the command.
		{&ledger.StatusError{Status: 409, Code: "LOCAL_VERDICT_LOCKED_CONTRACTS"}, false},
		{&ledger.StatusError{Status: 409, Code: "CONTRACT_NOT_ACTIVE"}, true},
		{&ledger.StatusError{Status: 400, Code: "DAML_INTERPRETATION_ERROR"}, true},
		{&ledger.StatusError{Status: 400, Code: "INVALID_ARGUMENT"}, false},
		{&ledger.StatusError{Status: 400, Code: "MISSING_FIELD"}, false},
		{&ledger.StatusError{Status: 400, Code: "SOME_UNKNOWN_CODE"}, false},
		{&ledger.StatusError{Status: 404, Code: "PACKAGE_NOT_FOUND"}, false},
		{&ledger.StatusError{Status: 404, Code: "DAML_AUTHORIZATION_ERROR"}, false},
		{&ledger.StatusError{Status: 404}, false},
		{&ledger.StatusError{Status: 400}, false},
		{&ledger.StatusError{Status: 403, Code: "PERMISSION_DENIED"}, false},
		{&ledger.StatusError{Status: 401, Code: "UNAUTHENTICATED"}, false},
		{&ledger.StatusError{Status: 503, Code: "UNAVAILABLE"}, false},
		{errors.New("ledger: POST /v2/interactive-submission/prepare: connection refused"), false},
		{ledger.ErrPreparedTransactionTooLarge, false},
	} {
		f := &fakeLedger{ends: []int64{3}, prepErr: tc.err}
		a, err := Prepare(ctx, f, ledger.PrepareRequest{})
		if tc.rejected && (err != nil || a.Outcome != OutcomeRejected || a.RejectCode == "") {
			t.Errorf("%v: got %+v, %v; want rejected", tc.err, a, err)
		}
		if !tc.rejected && !errors.Is(err, ErrEnvironment) {
			t.Errorf("%v: err = %v; want ErrEnvironment", tc.err, err)
		}
	}
	// The decoder fails closed on a V4 transaction: environment, not an answer.
	ps, _ := fixture(t, "single-actas-v2.response.json")
	ps.Transaction = append([]byte{0xff, 0xff}, ps.Transaction...)
	if _, err := Prepare(ctx, &fakeLedger{ends: []int64{1}, prep: ps}, ledger.PrepareRequest{}); !errors.Is(err, ErrEnvironment) {
		t.Errorf("undecodable: err = %v", err)
	}
}

// TestNormalizedTwoRunEquality: two answers for the same command that
// differ only in volatile and per-run values (party ids, hash, offsets,
// cost) normalize to the same bytes; a changed tree does not.
func TestNormalizedTwoRunEquality(t *testing.T) {
	ps, _ := fixture(t, "single-actas-v2.response.json")
	ctx := context.Background()
	a1, err := Prepare(ctx, &fakeLedger{ends: []int64{17}, prep: ps}, ledger.PrepareRequest{})
	if err != nil {
		t.Fatal(err)
	}
	a2 := *a1
	a2.LedgerEndBefore, a2.LedgerEndAfter, a2.Hash[0], a2.CostEstimation = 99, 99, 0xee, json.RawMessage(`{"estimationTimestamp":"2030-01-01T00:00:00Z","confirmationRequestTrafficCostEstimation":"1"}`)
	alice := a1.Tree.Roots[0].Signatories[0]
	in1 := Input{Mode: "create", ActAs: []string{alice}, Names: Names{alice: "Alice"}}
	// Run 2 has a different ledger id for Alice; rename it throughout.
	other := "Alice-run2::1220ff"
	t2 := renameParty(a1.Tree, alice, other)
	a2.Tree = t2
	in2 := Input{Mode: "create", ActAs: []string{other}, Names: Names{other: "Alice"}}
	n1, _ := NormalizedJSON(Normalize(in1, a1))
	n2, _ := NormalizedJSON(Normalize(in2, &a2))
	if !bytes.Equal(n1, n2) {
		t.Fatalf("normalized differ:\n%s\n%s", n1, n2)
	}
	if bytes.Contains(n1, []byte("::")) || bytes.Contains(n1, []byte("cost")) || bytes.Contains(n1, []byte("ledgerEnd")) {
		t.Errorf("normalized form leaks a per-run value:\n%s", n1)
	}
	r := NewReport(in1, a1)
	if r.CostEstimation == nil || r.Normalized.Outcome != OutcomeInterpretable || len(r.RequiredAuthorizers) == 0 || r.RequiredAuthorizers[0] != "Alice" {
		t.Errorf("report = %+v", r)
	}
	a3 := a2
	a3.Tree = renameParty(t2, other, "Mallory::1")
	n3, _ := NormalizedJSON(Normalize(in2, &a3))
	if bytes.Equal(n1, n3) {
		t.Error("a different signatory normalized to the same bytes")
	}
}

func TestReportSanitizesAndRenders(t *testing.T) {
	ps, _ := fixture(t, "single-actas-v2.response.json")
	a, err := Prepare(context.Background(), &fakeLedger{ends: []int64{17}, prep: ps}, ledger.PrepareRequest{})
	if err != nil {
		t.Fatal(err)
	}
	a.CostEstimation = json.RawMessage("{\"x\":\"\u001b[31mred\u202e\"}")
	r := NewReport(Input{Mode: "create", Names: Names{}}, a)
	var tb, jb bytes.Buffer
	if err := WriteText(&tb, r); err != nil {
		t.Fatal(err)
	}
	if err := WriteJSON(&jb, r); err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{tb.String(), jb.String()} {
		if strings.ContainsAny(out, "\u001b\u202e") || strings.Contains(out, "\\u001b") {
			t.Errorf("unsanitized control in output:\n%s", out)
		}
	}
	if !strings.Contains(tb.String(), "decoded, hash not verified") || !strings.Contains(tb.String(), "ledger end: 17 before, 17 after") {
		t.Errorf("text output:\n%s", tb.String())
	}
	rej := NewReport(Input{Mode: "create"}, &Answer{Outcome: OutcomeRejected, RejectCode: "DAML_AUTHORIZATION_ERROR", RejectStatus: 400})
	tb.Reset()
	_ = WriteText(&tb, rej)
	if !strings.Contains(tb.String(), "rejected by the participant: DAML_AUTHORIZATION_ERROR (HTTP 400)") {
		t.Errorf("rejection text:\n%s", tb.String())
	}
}

// fakeRunnerLedger is a runner.Ledger that commits every submit.
type fakeRunnerLedger struct{ submitted []string }

func (f *fakeRunnerLedger) AllocateParty(_ context.Context, hint string) (string, error) {
	return hint + "::1220aa", nil
}

func (f *fakeRunnerLedger) SubmitAndWait(_ context.Context, req ledger.SubmitRequest) (*ledger.Update, error) {
	f.submitted = append(f.submitted, req.CommandID)
	cid := "00" + strings.Repeat("cd", 32)
	ev := `[{"CreatedEvent":{"contractId":"` + cid + `","templateId":"#app:Main:Note","packageName":"app"}}]`
	return &ledger.Update{ID: "u-" + req.CommandID, Events: json.RawMessage(ev)}, nil
}

// TestInterceptorCapturesTarget: earlier steps commit through the real
// runner, the target is captured and never submitted, later steps never run.
func TestInterceptorCapturesTarget(t *testing.T) {
	real := &fakeRunnerLedger{}
	sc := runner.Scenario{Name: "s", Parties: []string{"Alice"}, Steps: []runner.Step{
		{ID: "mk", ActAs: []string{"Alice"}, Create: &runner.Create{Template: "#app:Main:Note", Args: map[string]any{"owner": "$Alice"}}},
		{ID: "arch", ActAs: []string{"Alice"}, Exercise: &runner.Exercise{Contract: "00" + strings.Repeat("cd", 32), Choice: "Archive", Args: map[string]any{}}},
		{ID: "never", ActAs: []string{"Alice"}, Create: &runner.Create{Template: "#app:Main:Note", Args: map[string]any{}}},
	}}
	ic := NewInterceptor(real, "arch", 1)
	rep, err := runner.RunWith(context.Background(), ic, sc, runner.Deps{AdminUserID: "cdx", ActingUserID: "cdx"})
	if err != nil {
		t.Fatal(err)
	}
	req, ok := ic.Captured()
	if !ok || len(real.submitted) != 1 || !strings.HasSuffix(real.submitted[0], "-mk") {
		t.Fatalf("captured %v, submitted %v", ok, real.submitted)
	}
	c, err := Reencode(req.Commands[0])
	if err != nil || c.Kind != KindExercise || c.ContractID != "00"+strings.Repeat("cd", 32) || c.Choice != "Archive" {
		t.Fatalf("captured command = %+v, %v (%s)", c, err, req.Commands[0])
	}
	if rep.Document.Parties["Alice"] == "" {
		t.Error("party map missing")
	}
	// Anything after the target is refused.
	if _, err := ic.SubmitAndWait(context.Background(), ledger.SubmitRequest{CommandID: "x-later"}); !errors.Is(err, errPastTarget) {
		t.Errorf("submit after target: err = %v", err)
	}
	// A mismatched id at the target position fails closed.
	ic2 := NewInterceptor(real, "other", 0)
	if _, err := ic2.SubmitAndWait(context.Background(), ledger.SubmitRequest{CommandID: "r-mk"}); !errors.Is(err, errPastTarget) {
		t.Errorf("mismatched target: err = %v", err)
	}
}

// TestRejectionCodeListIsClosed pins the exact content of the closed list of
// rejection codes (M3 S9, independent security review #329 LOW-1) and the IsRejection rule, so
// that adding or removing a code is a visible, reviewed change to this test.
func TestRejectionCodeListIsClosed(t *testing.T) {
	want := []string{
		"COMMAND_PREPROCESSING_FAILED", "CONTRACT_NOT_ACTIVE", "DAML_AUTHORIZATION_ERROR",
		"DAML_INTERPRETATION_ERROR", "DUPLICATE_CONTRACT_KEY", "INCONSISTENT_CONTRACT_KEY",
		"INTERPRETATION_USER_ERROR", "TEMPLATE_PRECONDITION_VIOLATED", "UNHANDLED_EXCEPTION",
	}
	var got []string
	for c := range rejectionCode {
		got = append(got, c)
	}
	sort.Strings(got)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("rejection codes = %v, want %v", got, want)
	}
	// Every listed code is a rejection on 400 and 409 only; CONTRACT_NOT_FOUND only on 404.
	for _, c := range want {
		for _, st := range []int{400, 409} {
			if !IsRejection(st, c) {
				t.Errorf("IsRejection(%d, %s) = false", st, c)
			}
		}
		for _, st := range []int{200, 401, 403, 404, 429, 500, 503} {
			if IsRejection(st, c) {
				t.Errorf("IsRejection(%d, %s) = true", st, c)
			}
		}
	}
	if !IsRejection(404, "CONTRACT_NOT_FOUND") || IsRejection(400, "CONTRACT_NOT_FOUND") || IsRejection(409, "CONTRACT_NOT_FOUND") {
		t.Error("CONTRACT_NOT_FOUND must be a rejection on 404 and nowhere else")
	}
	for _, st := range []int{400, 404, 409} {
		if IsRejection(st, "") {
			t.Errorf("IsRejection(%d, \"\") = true: a bare status is never a rejection", st)
		}
	}
}

// TestPrepareRealS0Rejections feeds the two REAL 400 answers captured on a
// 3.7.4 sandbox in slice S0 (the response files of the
// interp-fail-missing-authorization and interp-fail-contract-not-found
// rows) through the REAL ledger client (an httptest loopback server stands
// in for the participant) and through Prepare. Both must be rejections with
// the code the fixture carries. The same bodies with the code swapped for a
// request-format or unknown code, or served with another status, must NOT
// be rejections: they are environment (LOW-1).
func TestPrepareRealS0Rejections(t *testing.T) {
	rows := []struct{ file, code string }{
		{"interp-fail-missing-authorization.response.json", "DAML_AUTHORIZATION_ERROR"},
		{"interp-fail-contract-not-found.response.json", "COMMAND_PREPROCESSING_FAILED"},
	}
	// prepareVia serves body with status for the prepare call (and a fixed
	// ledger end of 7 for both reads) and returns what Prepare makes of it.
	prepareVia := func(status int, body []byte) (*Answer, error) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/v2/state/ledger-end":
				_, _ = w.Write([]byte(`{"offset":7}`))
			case "/v2/interactive-submission/prepare":
				w.WriteHeader(status)
				_, _ = w.Write(body)
			default:
				w.WriteHeader(404)
			}
		}))
		defer srv.Close()
		c, err := ledger.New(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		req := ledger.PrepareRequest{
			CommandID: "cdx-s9-real-s0", UserID: "cdx", ActAs: []string{"Alice::1220aa"},
			Commands:       []json.RawMessage{json.RawMessage(`{"CreateCommand":{"templateId":"#p:M:T","createArguments":{}}}`)},
			SynchronizerID: "sync::1220bb",
		}
		return Prepare(context.Background(), c, req)
	}
	for _, row := range rows {
		b, err := os.ReadFile(filepath.Join("..", "prepared", "testdata", "real", "sdk-3.7.4", row.file))
		if err != nil {
			t.Fatal(err)
		}
		// The fixture really is a 400 answer with the expected code (guards the test input).
		var env struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal(b, &env); err != nil || env.Code != row.code {
			t.Fatalf("%s: fixture code %q (%v), want %q", row.file, env.Code, err, row.code)
		}
		a, err := prepareVia(400, b)
		if err != nil || a.Outcome != OutcomeRejected || a.RejectCode != row.code || a.RejectStatus != 400 {
			t.Errorf("%s: real 400 row: got %+v, %v; want a rejection with %s", row.file, a, err, row.code)
		}
		// Twin 1: the same body with a request-format code is environment.
		for _, other := range []string{"INVALID_ARGUMENT", "MISSING_FIELD", "NOT_A_LISTED_CODE"} {
			swapped := bytes.Replace(b, []byte(`"code":"`+row.code+`"`), []byte(`"code":"`+other+`"`), 1)
			if bytes.Equal(swapped, b) {
				t.Fatalf("%s: could not swap the code", row.file)
			}
			if _, err := prepareVia(400, swapped); !errors.Is(err, ErrEnvironment) {
				t.Errorf("%s with code %s: err = %v, want ErrEnvironment", row.file, other, err)
			}
		}
		// Twin 2: the same real body served with a status that is not a decision is environment.
		for _, st := range []int{401, 403, 429, 500, 503} {
			if _, err := prepareVia(st, b); !errors.Is(err, ErrEnvironment) {
				t.Errorf("%s served as HTTP %d: err = %v, want ErrEnvironment", row.file, st, err)
			}
		}
	}
}

// TestInterceptorRefusesEarlyTargetID covers independent security review #329 LOW-2: a submit
// BEFORE the target position whose command id is exactly the target step's
// own command id (32 hex run id, hyphen, target id) is refused with
// errEarlyTarget and never reaches the real ledger; an earlier step whose id
// merely ENDS with the target id after a hyphen is a different step and is
// still committed.
func TestInterceptorRefusesEarlyTargetID(t *testing.T) {
	run := strings.Repeat("0a", 16) // 32 lowercase hex characters
	real := &fakeRunnerLedger{}
	ic := NewInterceptor(real, "arch", 2)
	ctx := context.Background()
	// An earlier step called "pre-arch" has a command id that ends in "-arch": allowed.
	if _, err := ic.SubmitAndWait(ctx, ledger.SubmitRequest{CommandID: run + "-pre-arch"}); err != nil {
		t.Fatalf("earlier step pre-arch: %v", err)
	}
	// An earlier submit carrying exactly the target's command id: refused, not delegated.
	if _, err := ic.SubmitAndWait(ctx, ledger.SubmitRequest{CommandID: run + "-arch"}); !errors.Is(err, errEarlyTarget) {
		t.Fatalf("early target id: err = %v, want errEarlyTarget", err)
	}
	if len(real.submitted) != 1 || !strings.HasSuffix(real.submitted[0], "-pre-arch") {
		t.Errorf("submitted to the real ledger = %v, want only the pre-arch step", real.submitted)
	}
	if _, ok := ic.Captured(); ok {
		t.Error("an early submit must not capture anything")
	}
	// isTargetCommandID is exact: wrong run id shape, wrong separator, extra prefix or suffix are not the target.
	for cid, want := range map[string]bool{
		run + "-arch":                  true,
		run + "-archx":                 false,
		run + "-pre-arch":              false,
		run + "arch":                   false,
		strings.ToUpper(run) + "-arch": false,
		run[:31] + "-arch":             false,
		"x" + run + "-arch":            false,
		"-arch":                        false,
		"":                             false,
	} {
		if got := isTargetCommandID(cid, "arch"); got != want {
			t.Errorf("isTargetCommandID(%q) = %v, want %v", cid, got, want)
		}
	}
}
