// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/junit"
	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/parties"
	"github.com/spinnaker-wind/canton-dx/internal/selector"
)

// Fake is an in-memory ledger for runner tests. It does not start goroutines.
type Fake struct {
	mu      sync.Mutex
	n       int
	Reject  func(ledger.SubmitRequest) error
	Submits []ledger.SubmitRequest
	// Allocates counts AllocateParty calls so L-32 can assert that an
	// invalid step id fails before any ledger call.
	Allocates int
	// HexPackageIDs, when set, rewrites a create's package-name
	// templateId to <64-hex>:Module:Entity and adds packageName, as
	// a real JSON API v2 created event does (L-33).
	HexPackageIDs map[string]string
	// ExerciseResult, if non-nil, is used as the JSON exerciseResult
	// instead of the default string "ok" (L-31).
	ExerciseResult any
}

func (f *Fake) AllocateParty(_ context.Context, hint string) (string, error) {
	f.mu.Lock()
	f.Allocates++
	f.mu.Unlock()
	if hint == "" {
		return "", fmt.Errorf("hint required")
	}
	return hint + "::fp", nil
}

func (f *Fake) SubmitAndWait(_ context.Context, req ledger.SubmitRequest) (*ledger.Update, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Submits = append(f.Submits, req)
	if f.Reject != nil {
		if err := f.Reject(req); err != nil {
			return nil, err
		}
	}
	f.n++
	id := fmt.Sprintf("upd-%d", f.n)
	events, err := f.eventsFor(req, f.n)
	if err != nil {
		return nil, err
	}
	return &ledger.Update{ID: id, Events: events}, nil
}

func (f *Fake) eventsFor(req ledger.SubmitRequest, n int) (json.RawMessage, error) {
	if len(req.Commands) == 0 {
		return nil, fmt.Errorf("no commands")
	}
	var wrap map[string]json.RawMessage
	if err := json.Unmarshal(req.Commands[0], &wrap); err != nil {
		return nil, err
	}
	if body, ok := wrap["CreateCommand"]; ok {
		var c struct {
			TemplateID string `json:"templateId"`
		}
		if err := json.Unmarshal(body, &c); err != nil {
			return nil, err
		}
		ev := map[string]any{"contractId": fmt.Sprintf("cid-%d", n), "templateId": c.TemplateID}
		if hexID, name, short, ok := f.hexRewrite(c.TemplateID); ok {
			ev["templateId"] = hexID + ":" + short
			ev["packageName"] = name
		}
		return json.Marshal([]map[string]any{{"CreatedEvent": ev}})
	}
	if _, ok := wrap["ExerciseCommand"]; ok {
		res := any("ok")
		if f.ExerciseResult != nil {
			res = f.ExerciseResult
		}
		return json.Marshal([]map[string]any{
			{"ExercisedEvent": map[string]any{"exerciseResult": res}},
		})
	}
	return nil, fmt.Errorf("unknown command")
}

func (f *Fake) hexRewrite(templateID string) (hexID, name, short string, ok bool) {
	if len(f.HexPackageIDs) == 0 {
		return "", "", "", false
	}
	t := strings.TrimPrefix(templateID, "#")
	parts := strings.Split(t, ":")
	if len(parts) != 3 {
		return "", "", "", false
	}
	name = parts[0]
	hexID, ok = f.HexPackageIDs[name]
	if !ok || hexID == "" {
		return "", "", "", false
	}
	return hexID, name, parts[1] + ":" + parts[2], true
}

func iouScenario() Scenario {
	return Scenario{
		Name:    "iou-transfer",
		Parties: []string{"Bank", "Alice", "Bob"},
		Steps: []Step{
			{
				ID:    "issue",
				ActAs: []string{"Bank"},
				Create: &Create{
					Template: "Iou:Iou",
					Args:     map[string]any{"issuer": "$Bank", "owner": "$Alice", "amount": "100.0"},
				},
			},
			{
				ID:    "transfer",
				ActAs: []string{"Alice"},
				Exercise: &Exercise{
					Contract: "$issue.created[Iou:Iou]",
					Choice:   "Transfer",
					Args:     map[string]any{"newOwner": "$Bob"},
				},
			},
		},
	}
}

func TestRunCreateThenExercise(t *testing.T) {
	f := &Fake{}
	rep, err := Run(context.Background(), f, iouScenario(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Steps) != 2 || !rep.Steps[0].Committed || !rep.Steps[1].Committed {
		t.Fatalf("steps=%+v", rep.Steps)
	}
	if rep.Steps[0].UpdateID == "" || rep.Steps[1].UpdateID == "" {
		t.Fatal("missing updateId")
	}
	if len(f.Submits) != 2 {
		t.Fatalf("submits=%d", len(f.Submits))
	}
	var ex struct {
		ExerciseCommand struct {
			ContractID string `json:"contractId"`
			Choice     string `json:"choice"`
		} `json:"ExerciseCommand"`
	}
	if err := json.Unmarshal(f.Submits[1].Commands[0], &ex); err != nil {
		t.Fatal(err)
	}
	if ex.ExerciseCommand.ContractID != "cid-1" || ex.ExerciseCommand.Choice != "Transfer" {
		t.Fatalf("exercise=%+v", ex.ExerciseCommand)
	}
	// actAs must be party ids, not names
	if got := f.Submits[0].ActAs; len(got) != 1 || !strings.HasSuffix(got[0], "::fp") {
		t.Fatalf("actAs=%v", got)
	}
	if err := junit.Write(&strings.Builder{}, rep.Suite); err != nil {
		t.Fatal(err)
	}
	if len(rep.Suite.Cases) != 2 || rep.Suite.Cases[0].Outcome != exitcode.OutcomePass || rep.Suite.Cases[1].Outcome != exitcode.OutcomePass {
		t.Fatalf("junit=%+v", rep.Suite.Cases)
	}
}

func TestRunRejectedSubmit(t *testing.T) {
	f := &Fake{Reject: func(req ledger.SubmitRequest) error {
		if strings.HasSuffix(req.CommandID, "-transfer") {
			return ledgerRejection("DAML_AUTHORIZATION_ERROR")
		}
		return nil
	}}
	rep, err := Run(context.Background(), f, iouScenario(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Steps) != 2 || !rep.Steps[0].Committed || rep.Steps[1].Committed {
		t.Fatalf("steps=%+v", rep.Steps)
	}
	if !strings.Contains(rep.Steps[1].Reason, "DAML_AUTHORIZATION_ERROR") {
		t.Fatalf("reason=%q", rep.Steps[1].Reason)
	}
	if rep.Suite.Cases[1].Outcome != exitcode.OutcomeFail {
		t.Fatalf("junit outcome=%q", rep.Suite.Cases[1].Outcome)
	}
}

func TestRunNormalizesPackageName(t *testing.T) {
	f := &Fake{}
	sc := Scenario{
		Name:    "pkg",
		Parties: []string{"Alice"},
		Steps: []Step{
			{
				ID:     "issue",
				ActAs:  []string{"Alice"},
				Create: &Create{Template: "my-pkg:Main:Iou", Args: map[string]any{"owner": "$Alice"}},
			},
			{
				ID:       "xfer",
				ActAs:    []string{"Alice"},
				Exercise: &Exercise{Contract: "$issue.created[my-pkg:Main:Iou]", Choice: "Archive", Args: map[string]any{}},
			},
		},
	}
	rep, err := Run(context.Background(), f, sc, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Steps[0].Committed || !rep.Steps[1].Committed {
		t.Fatalf("steps=%+v", rep.Steps)
	}
	var cr struct {
		CreateCommand struct {
			TemplateID string `json:"templateId"`
		} `json:"CreateCommand"`
	}
	if err := json.Unmarshal(f.Submits[0].Commands[0], &cr); err != nil {
		t.Fatal(err)
	}
	if cr.CreateCommand.TemplateID != "#my-pkg:Main:Iou" {
		t.Fatalf("template sent to ledger: %q", cr.CreateCommand.TemplateID)
	}
}

func TestRunNoLeftoverGoroutines(t *testing.T) {
	before := runtime.NumGoroutine()
	for i := 0; i < 5; i++ {
		if _, err := Run(context.Background(), &Fake{}, iouScenario(), "admin"); err != nil {
			t.Fatal(err)
		}
	}
	runtime.GC()
	after := runtime.NumGoroutine()
	if after > before+5 {
		t.Fatalf("goroutines before=%d after=%d", before, after)
	}
}

func TestRunRequiresStepsAndLedger(t *testing.T) {
	if _, err := Run(context.Background(), nil, iouScenario(), "admin"); err == nil {
		t.Fatal("nil ledger")
	}
	if _, err := Run(context.Background(), &Fake{}, Scenario{Name: "x"}, "admin"); err == nil {
		t.Fatal("empty steps")
	}
}

func TestRunInvalidStepIDMakesZeroLedgerCalls(t *testing.T) {
	f := &Fake{}
	sc := iouScenario()
	sc.Steps[0].ID = "step 1"
	_, err := Run(context.Background(), f, sc, "admin")
	if err == nil || !strings.Contains(err.Error(), "invalid step id") {
		t.Fatalf("err=%v", err)
	}
	if f.Allocates != 0 || len(f.Submits) != 0 {
		t.Fatalf("ledger was called: allocates=%d submits=%d", f.Allocates, len(f.Submits))
	}

	f = &Fake{}
	sc = iouScenario()
	sc.Steps[0].ID = "A" + strings.Repeat("b", 128)
	_, err = Run(context.Background(), f, sc, "admin")
	if err == nil || !strings.Contains(err.Error(), "invalid step id") {
		t.Fatalf("over-long id err=%v", err)
	}
	if f.Allocates != 0 || len(f.Submits) != 0 {
		t.Fatalf("over-long id called ledger: allocates=%d submits=%d", f.Allocates, len(f.Submits))
	}
}

func TestRunCommandIDIsRunAndStep(t *testing.T) {
	f := &Fake{}
	if _, err := Run(context.Background(), f, iouScenario(), "admin"); err != nil {
		t.Fatal(err)
	}
	if len(f.Submits) != 2 {
		t.Fatalf("submits=%d", len(f.Submits))
	}
	cmdIssue := regexp.MustCompile(`^[0-9a-f]{32}-issue$`)
	cmdXfer := regexp.MustCompile(`^[0-9a-f]{32}-transfer$`)
	if !cmdIssue.MatchString(f.Submits[0].CommandID) {
		t.Fatalf("issue commandId=%q", f.Submits[0].CommandID)
	}
	if !cmdXfer.MatchString(f.Submits[1].CommandID) {
		t.Fatalf("transfer commandId=%q", f.Submits[1].CommandID)
	}
	if f.Submits[0].CommandID[:32] != f.Submits[1].CommandID[:32] {
		t.Fatalf("run id should be shared: %q vs %q", f.Submits[0].CommandID, f.Submits[1].CommandID)
	}
	for i, req := range f.Submits {
		if req.UserID != ledger.DefaultUserID {
			t.Fatalf("submit[%d] userId=%q, want %q (empty userId is Canton INVALID_TOKEN)", i, req.UserID, ledger.DefaultUserID)
		}
	}
}

func TestRunJUnitPreservesStepOrder(t *testing.T) {
	f := &Fake{}
	sc := Scenario{
		Name:    "order",
		Parties: []string{"Alice"},
		Steps: []Step{
			{ID: "zebra", ActAs: []string{"Alice"}, Create: &Create{Template: "Iou:Iou", Args: map[string]any{"owner": "$Alice"}}},
			{ID: "alpha", ActAs: []string{"Alice"}, Create: &Create{Template: "Iou:Iou", Args: map[string]any{"owner": "$Alice"}}},
		},
	}
	rep, err := Run(context.Background(), f, sc, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Suite.PreserveOrder {
		t.Fatal("PreserveOrder should be set")
	}
	if len(rep.Suite.Cases) != 2 || rep.Suite.Cases[0].Name != "zebra" || rep.Suite.Cases[1].Name != "alpha" {
		t.Fatalf("cases=%+v", rep.Suite.Cases)
	}
	var buf strings.Builder
	if err := junit.Write(&buf, rep.Suite); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	zi := strings.Index(out, `name="zebra"`)
	ai := strings.Index(out, `name="alpha"`)
	if zi < 0 || ai < 0 || zi > ai {
		t.Fatalf("xml order: %s", out)
	}
}

func TestRunHexPackageIDsMatchNameAndShortForm(t *testing.T) {
	hexID := strings.Repeat("ab", 32)
	f := &Fake{HexPackageIDs: map[string]string{"my-pkg": hexID}}
	sc := Scenario{
		Name:    "hex",
		Parties: []string{"Alice"},
		Steps: []Step{
			{ID: "issue", ActAs: []string{"Alice"}, Create: &Create{Template: "my-pkg:Main:Iou", Args: map[string]any{"owner": "$Alice"}}},
			{ID: "byName", ActAs: []string{"Alice"}, Exercise: &Exercise{Contract: "$issue.created[#my-pkg:Main:Iou]", Choice: "Archive", Args: map[string]any{}}},
			{ID: "byShort", ActAs: []string{"Alice"}, Exercise: &Exercise{Contract: "$issue.created[Main:Iou]", Choice: "Archive", Args: map[string]any{}}},
			{ID: "byHex", ActAs: []string{"Alice"}, Exercise: &Exercise{Contract: "$issue.created[" + hexID + ":Main:Iou]", Choice: "Archive", Args: map[string]any{}}},
		},
	}
	rep, err := Run(context.Background(), f, sc, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Steps) != 4 || !rep.Steps[0].Committed || !rep.Steps[1].Committed || !rep.Steps[2].Committed || !rep.Steps[3].Committed {
		t.Fatalf("steps=%+v", rep.Steps)
	}
	wantTmpl := hexID + ":Main:Iou"
	for i, req := range f.Submits[1:] {
		var ex struct {
			ExerciseCommand struct {
				ContractID string `json:"contractId"`
				TemplateID string `json:"templateId"`
			} `json:"ExerciseCommand"`
		}
		if err := json.Unmarshal(req.Commands[0], &ex); err != nil {
			t.Fatal(err)
		}
		if ex.ExerciseCommand.ContractID != "cid-1" {
			t.Fatalf("submit %d contractId=%q", i+1, ex.ExerciseCommand.ContractID)
		}
		// I-BF: a short $step.created[Main:Iou] selector must send
		// the stored full templateId, not the short form. The
		// name-form and hex-form selectors may still send their
		// own Normalize'd text; the short one is the one that
		// used to be package-less.
		if i == 1 && ex.ExerciseCommand.TemplateID != wantTmpl {
			t.Fatalf("byShort templateId=%q, want %q", ex.ExerciseCommand.TemplateID, wantTmpl)
		}
	}
}

func TestRunResultUnquoteAndRejectNonStringContract(t *testing.T) {
	// String exercise result is unquoted when substituted into arguments.
	f := &Fake{}
	sc := iouScenario()
	sc.Steps = append(sc.Steps, Step{
		ID:    "note",
		ActAs: []string{"Alice"},
		Create: &Create{
			Template: "Iou:Iou",
			Args:     map[string]any{"memo": "$transfer.result"},
		},
	})
	if _, err := Run(context.Background(), f, sc, "admin"); err != nil {
		t.Fatal(err)
	}
	var cr struct {
		CreateCommand struct {
			Args map[string]any `json:"createArguments"`
		} `json:"CreateCommand"`
	}
	if err := json.Unmarshal(f.Submits[2].Commands[0], &cr); err != nil {
		t.Fatal(err)
	}
	if cr.CreateCommand.Args["memo"] != "ok" {
		t.Fatalf("unquoted result in args: %#v", cr.CreateCommand.Args)
	}

	// Non-string result is passed as raw JSON in arguments.
	f = &Fake{ExerciseResult: map[string]any{"n": 1}}
	sc = iouScenario()
	sc.Steps = append(sc.Steps, Step{
		ID:    "note",
		ActAs: []string{"Alice"},
		Create: &Create{
			Template: "Iou:Iou",
			Args:     map[string]any{"payload": "$transfer.result"},
		},
	})
	if _, err := Run(context.Background(), f, sc, "admin"); err != nil {
		t.Fatal(err)
	}
	raw := string(f.Submits[2].Commands[0])
	if !strings.Contains(raw, `"payload":{"n":1}`) {
		t.Fatalf("non-string result not raw JSON: %s", raw)
	}

	// Non-string result used as a contract id is rejected; create still ran.
	f = &Fake{ExerciseResult: map[string]any{"n": 1}}
	sc = iouScenario()
	sc.Steps = append(sc.Steps, Step{
		ID:       "again",
		ActAs:    []string{"Alice"},
		Exercise: &Exercise{Contract: "$transfer.result", Choice: "Archive", Args: map[string]any{}},
	})
	rep, err := Run(context.Background(), f, sc, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Steps) != 3 || !rep.Steps[0].Committed || !rep.Steps[1].Committed || rep.Steps[2].Committed {
		t.Fatalf("steps=%+v", rep.Steps)
	}
	if !strings.Contains(rep.Steps[2].Reason, "not a string") {
		t.Fatalf("reason=%q", rep.Steps[2].Reason)
	}
	if len(f.Submits) != 2 {
		t.Fatalf("again should not have been submitted: %d", len(f.Submits))
	}
}

// writeRawStatus writes a complete HTTP response with an attacker-
// controlled reason phrase (httptest/WriteHeader cannot do this).
func writeRawStatus(t *testing.T, w http.ResponseWriter, statusLine, contentType, body string) {
	t.Helper()
	hj, ok := w.(http.Hijacker)
	if !ok {
		t.Fatal("ResponseWriter is not a Hijacker")
	}
	conn, bufrw, err := hj.Hijack()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if contentType == "" {
		_, _ = fmt.Fprintf(bufrw, "HTTP/1.1 %s\r\nConnection: close\r\nContent-Length: 0\r\n\r\n", statusLine)
	} else {
		_, _ = fmt.Fprintf(bufrw, "HTTP/1.1 %s\r\nContent-Type: %s\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s",
			statusLine, contentType, len(body), body)
	}
	if err := bufrw.Flush(); err != nil {
		t.Errorf("flush: %v", err)
	}
}

// TestRuntimeNoLeak is the ship-blocker named in the choice-arg
// visibility design: a 4xx or 5xx ledger body that holds a secret
// marker must not appear in the step Reason, the JUnit failure
// message, or any string the runner itself returns. It also covers
// a crafted status line ("400 <secret>") and a 3xx response whose
// reason phrase is a secret: only the numeric status code may
// appear. The body leak existed at transport.go:181; the reason-
// phrase residual is this follow-up. YAML-parse and recover/panic
// cases from that design are not in this package yet and are left
// for the slice that adds them.
func TestRuntimeNoLeak(t *testing.T) {
	marker := "cdx-marker-SECRET-should-never-leak-9f86d081"
	token := "ghp_notarealtoken_LEAKME_0123456789abcdef"
	contract := `{"contractId":"00abcdeadbeef","payload":{"salt":"` + marker + `"}}`
	bodies := []struct {
		name      string
		status    int
		rawStatus string
		body      string
		leaks     []string
	}{
		{
			name:   "4xx secret token and marker",
			status: http.StatusUnauthorized,
			body:   `{"error":"rejected ` + token + `","hint":"` + marker + `"}`,
			leaks:  []string{marker, token, "rejected", "hint"},
		},
		{
			name:   "5xx contract payload",
			status: http.StatusInternalServerError,
			body:   `{"code":"COMMAND_PREPROCESSING_FAILED","cause":` + contract + `}`,
			leaks:  []string{marker, "00abcdeadbeef", "cause", "salt"},
		},
		{
			name:      "4xx crafted status line",
			status:    http.StatusBadRequest,
			rawStatus: "400 " + marker,
			body:      `{"error":"` + token + `"}`,
			leaks:     []string{marker, token},
		},
		{
			name:      "3xx secret reason",
			status:    http.StatusFound,
			rawStatus: "302 " + marker,
			body:      "",
			leaks:     []string{marker, "Found"},
		},
	}
	for _, tc := range bodies {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodPost && r.URL.Path == "/v2/parties":
					var body map[string]string
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Errorf("allocate body: %v", err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					hint := body["partyIdHint"]
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"partyDetails":{"party":"` + hint + `::fp","isLocal":true}}`))
				case r.Method == http.MethodPost && r.URL.Path == "/v2/commands/submit-and-wait-for-transaction":
					if tc.rawStatus != "" {
						ct := ""
						if tc.body != "" {
							ct = "application/json"
						}
						writeRawStatus(t, w, tc.rawStatus, ct, tc.body)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
				default:
					t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(srv.Close)
			c, err := ledger.New(srv.URL, ledger.WithHTTPClient(srv.Client()))
			if err != nil {
				t.Fatal(err)
			}
			sc := Scenario{
				Name:    "runtime-no-leak",
				Parties: []string{"Alice"},
				Steps: []Step{{
					ID:     "issue",
					ActAs:  []string{"Alice"},
					Create: &Create{Template: "Iou:Iou", Args: map[string]any{"owner": "$Alice"}},
				}},
			}
			rep, err := Run(context.Background(), c, sc, "admin")
			if err != nil {
				// A transport error on Allocate would fail Run; the
				// submit rejection must be a failed step, not a Run
				// error, so the report is still produced.
				t.Fatalf("Run: %v", err)
			}
			if len(rep.Steps) != 1 || rep.Steps[0].Committed {
				t.Fatalf("steps=%+v", rep.Steps)
			}
			var buf strings.Builder
			if err := junit.Write(&buf, rep.Suite); err != nil {
				t.Fatal(err)
			}
			xml := buf.String()
			haystacks := []struct{ name, s string }{
				{"Reason", rep.Steps[0].Reason},
				{"JUnit", xml},
				{"junit case Reason", rep.Suite.Cases[0].Reason},
			}
			for _, h := range haystacks {
				for _, leak := range tc.leaks {
					if strings.Contains(h.s, leak) {
						t.Errorf("%s leaked %q: %s", h.name, leak, h.s)
					}
				}
			}
			if !strings.Contains(rep.Steps[0].Reason, fmt.Sprintf("HTTP %d", tc.status)) {
				t.Fatalf("reason missing status: %q", rep.Steps[0].Reason)
			}
			if tc.status >= 400 && !strings.Contains(rep.Steps[0].Reason, "sha256=") {
				t.Fatalf("reason missing sha256: %q", rep.Steps[0].Reason)
			}
			if tc.status < 400 && strings.Contains(rep.Steps[0].Reason, "sha256=") {
				t.Fatalf("3xx reason unexpectedly includes body meta: %q", rep.Steps[0].Reason)
			}
			if tc.name == "5xx contract payload" && !strings.Contains(rep.Steps[0].Reason, "code=COMMAND_PREPROCESSING_FAILED") {
				t.Fatalf("reason missing allowlisted code: %q", rep.Steps[0].Reason)
			}
		})
	}
}

// substCase is one substValue input and the result this test expects.
// The zero value is not a valid row: name and in must be set.
type substCase struct {
	// name identifies the row in failure output, unique in the table.
	// Example: "unknown $ party fails closed".
	name string
	// in is the JSON-like value passed to substValue: nil, string,
	// map[string]any, []any, or another leaf (int, bool, float64). Example: 42.
	in any
	// want is the substituted value when errSub is empty. Maps and slices
	// are copies; non-string leaves equal in. Example: "Alice::test".
	want any
	// errSub is a fragment the fail-closed error must contain, including
	// the quoted name or step when the source uses %q. Empty means success.
	// Example: `unknown name "Nobody"`.
	errSub string
}

// TestSubstValueAndToken covers substValue/substToken: non-string leaves,
// map and slice walks, and fail-closed unknown $ tokens (see substValue and substToken).
//
// t is the running test, used to run each table row and record failures.
//
// Why: existing Run tests left those branches weakly covered; this pins
// leaf pass-through, walks, copy-not-mutate, and fail-closed unknown $ tokens.
func TestSubstValueAndToken(t *testing.T) {
	// pmap maps $Alice (no dot) to "Alice::test" (substToken party-map branch).
	pmap := parties.NewMap()
	if err := pmap.Put("Alice", "Alice::test"); err != nil { // err: Put failure; must be nil
		t.Fatalf("Put Alice: %v", err)
	}

	// store holds step "issue" (cid-1, result "res-1") and "quote" (ResultJSON {"n":1}).
	store := selector.NewStore()
	if err := store.Put("issue", selector.Outcome{
		Created: []selector.Created{{Template: "Iou:Iou", ID: "cid-1"}},
		Result:  "res-1",
	}); err != nil { // err: recording the issue fixture; must be nil
		t.Fatalf("Put issue: %v", err)
	}
	if err := store.Put("quote", selector.Outcome{
		ResultJSON: json.RawMessage(`{"n":1}`),
	}); err != nil { // err: recording the quote fixture; must be nil
		t.Fatalf("Put quote: %v", err)
	}

	// cases is the substValue table; each name points at one branch.
	cases := []substCase{
		{name: "nil leaf is returned as nil", in: nil, want: nil},
		{name: "int leaf becomes a decimal string (Int64 is a JSON string in the JSON API v2)", in: 42, want: "42"},
		{name: "int64 leaf becomes a decimal string", in: int64(-7500), want: "-7500"},
		{name: "int64 max keeps every digit", in: int64(9223372036854775807), want: "9223372036854775807"},
		{name: "bool leaf passes through", in: true, want: true},
		{name: "float64 leaf passes through", in: 1.5, want: 1.5},
		{name: "plain string is unchanged", in: "hello", want: "hello"},
		{name: "$Alice resolves in the party map", in: "$Alice", want: "Alice::test"},
		{
			name: "map walk substitutes strings and copies non-string leaves",
			in:   map[string]any{"owner": "$Alice", "amount": 100, "ok": true, "note": "plain"},
			want: map[string]any{"owner": "Alice::test", "amount": "100", "ok": true, "note": "plain"},
		},
		{
			name: "slice walk substitutes strings and copies other elements",
			in:   []any{"$Alice", 3, nil, "x"},
			want: []any{"Alice::test", "3", nil, "x"},
		},
		{
			name: "nested map in a slice resolves a created selector",
			in:   []any{map[string]any{"c": "$issue.created[Iou:Iou]"}},
			want: []any{map[string]any{"c": "cid-1"}},
		},
		{name: "string result token resolves", in: "$issue.result", want: "res-1"},
		{name: "JSON result token is returned as RawMessage", in: "$quote.result", want: json.RawMessage(`{"n":1}`)},
		{name: "unknown $ party fails closed", in: "$Nobody", errSub: `unknown name "Nobody"`},
		{name: "unknown $ party in a map fails closed", in: map[string]any{"p": "$Nobody"}, errSub: `unknown name "Nobody"`},
		{name: "unknown $ party in a slice fails closed", in: []any{"$Nobody"}, errSub: `unknown name "Nobody"`},
		{name: "unknown $ step fails closed", in: "$missing.result", errSub: `unknown step "missing"`},
		{name: "malformed $ selector fails closed", in: "$issue.nope", errSub: "expected .created or .result"},
	}

	// tc is the current row; the index is discarded (tc.name identifies it).
	for _, tc := range cases {
		// t is this row's subtest, used to record only this row's failures.
		t.Run(tc.name, func(t *testing.T) {
			// got is the substituted value, or nil when the call fails closed.
			// On success it must DeepEqual tc.want. Example: "Alice::test".
			// err is the fail-closed error, or nil on success; when tc.errSub
			// is set, err must contain that fragment (including a %q name or step).
			got, err := substValue(tc.in, pmap, store)
			if tc.errSub != "" {
				if err == nil || !strings.Contains(err.Error(), tc.errSub) {
					t.Fatalf("err=%v, want substring %q", err, tc.errSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("substValue: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v, want %#v", got, tc.want)
			}
		})
	}

	// original is a map plus nested slice; substValue must copy, not mutate, them (substValue copies maps and slices).
	original := map[string]any{"owner": "$Alice", "kids": []any{"$Alice", 1}}
	if _, err := substValue(original, pmap, store); err != nil { // the copy is discarded; err must be nil
		t.Fatalf("mutate check: %v", err)
	}
	if original["owner"] != "$Alice" {
		t.Errorf("input map mutated: owner=%v", original["owner"])
	}
	// kids is original["kids"]; it must still hold "$Alice", not the resolved id.
	kids := original["kids"].([]any)
	if kids[0] != "$Alice" || kids[1] != 1 {
		t.Errorf("input slice mutated: %v", kids)
	}
}

// TestEncodeCreateSendsIntegersAsStrings pins the wire form of the vault-starter-privacy Market
// arguments (a party, a list of parties, a Text and two Int fields written as bare YAML integers).
// Found live: the Canton JSON Ledger API v2 of SDK 3.7.4 answers a JSON number for an Int64 field
// with HTTP 500 LEDGER_API_INTERNAL_ERROR (Expected ujson.Str), so the integers must be JSON strings,
// while the party list stays a JSON array of strings.
func TestEncodeCreateSendsIntegersAsStrings(t *testing.T) {
	// pmap resolves $Operator, $Funder and $Borrower to full party ids.
	pmap := parties.NewMap()
	for name, id := range map[string]string{"Operator": "Operator::1", "Funder": "Funder::1", "Borrower": "Borrower::1"} {
		if err := pmap.Put(name, id); err != nil { // err: Put failure; must be nil
			t.Fatalf("Put %s: %v", name, err)
		}
	}
	// args is what the scenario loader produces for main.scenario.yaml's create-market step.
	args := map[string]any{
		"operator": "$Operator", "funders": []any{"$Funder"}, "borrower": "$Borrower",
		"asset": "USDC", "rateBps": int64(500), "lltvBps": int64(7500),
	}
	got, err := substValue(args, pmap, selector.NewStore())
	if err != nil {
		t.Fatalf("substValue: %v", err)
	}
	raw, err := encodeCreate("#vault-starter-privacy:Main:Market", got)
	if err != nil {
		t.Fatalf("encodeCreate: %v", err)
	}
	// want is the exact command JSON (encoding/json sorts map keys).
	want := `{"CreateCommand":{"createArguments":{"asset":"USDC","borrower":"Borrower::1","funders":["Funder::1"],"lltvBps":"7500","operator":"Operator::1","rateBps":"500"},"templateId":"#vault-starter-privacy:Main:Market"}}`
	if string(raw) != want {
		t.Fatalf("encoded command:\n got %s\nwant %s", raw, want)
	}
}
