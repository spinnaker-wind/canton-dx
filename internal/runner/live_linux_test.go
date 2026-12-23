// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/backend/sandbox"
	"github.com/spinnaker-wind/canton-dx/internal/ledger"
)

// TestLiveSandboxRunner is the e5 hook: start one M1-d sandbox,
// upload the M0 smoke DAR, run create-then-Archive (short selector,
// I-BF), Stop, and assert the process group is gone and the ports
// are free. It skips cleanly when dpm, Java, or the built smoke DAR
// is absent, so the go job stays green without a sandbox toolchain.
func TestLiveSandboxRunner(t *testing.T) {
	dpm := liveDPM()
	root := findRepoRoot()
	dar := liveDAR(root)
	if dpm == "" || dar == "" || !haveJava() {
		t.Skip("dpm, Java, or the M0 smoke DAR is not available; live hook runs in the sdk job")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()

	alloc, err := sandbox.NewAllocator(18901, sandbox.BlockSize)
	if err != nil {
		t.Fatal(err)
	}
	ports, err := alloc.Next()
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(root, "daml", "m0-smoke", "test")
	sb, err := sandbox.Start(ctx, sandbox.Config{
		Name:    "e5-hook",
		DPM:     dpm,
		Dir:     project,
		Ports:   ports,
		TempDir: t.TempDir(),
		NextPorts: func() (sandbox.Ports, error) {
			return alloc.Next()
		},
	})
	if err != nil {
		t.Fatalf("sandbox start: %v", err)
	}
	pid := sb.Pid()
	used := sb.Ports()
	t.Cleanup(func() {
		_ = sb.Stop()
	})

	rec := newLiveRecorder()
	client, err := ledger.New(
		fmt.Sprintf("http://127.0.0.1:%d", used.JSON),
		ledger.WithHTTPClient(&http.Client{Transport: rec, Timeout: 30 * time.Second}),
	)
	if err != nil {
		t.Fatal(err)
	}

	darBytes, err := os.ReadFile(dar)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.UploadDAR(ctx, darBytes); err != nil {
		t.Fatalf("upload dar: %v", err)
	}
	if _, err := client.LedgerEnd(ctx); err != nil {
		t.Fatalf("ledger-end: %v", err)
	}

	sc := Scenario{
		Name:    "e5-smoke-note",
		Parties: []string{"Alice", "Bob"},
		Steps: []Step{
			{
				ID:    "create",
				ActAs: []string{"Alice"},
				Create: &Create{
					Template: "m0-smoke-main:Smoke:Note",
					Args: map[string]any{
						"owner":  "$Alice",
						"reader": "$Bob",
						"body":   "e5-hook",
					},
				},
			},
			{
				ID:    "archive",
				ActAs: []string{"Alice"},
				Exercise: &Exercise{
					Contract: "$create.created[Smoke:Note]",
					Choice:   "Archive",
					Args:     map[string]any{},
				},
			},
		},
	}
	rep, err := Run(ctx, client, sc, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Steps) != 2 || !rep.Steps[0].Committed || !rep.Steps[1].Committed {
		t.Fatalf("steps=%+v", rep.Steps)
	}

	exTmpl, ok := rec.exerciseTemplateID()
	if !ok {
		t.Fatal("missing Archive exercise request")
	}
	if exTmpl == "" || exTmpl == "Smoke:Note" || !strings.Contains(exTmpl, "Smoke:Note") {
		t.Fatalf("I-BF: exercise templateId=%q, want a package-qualified Smoke:Note", exTmpl)
	}

	alice := rec.firstAllocatedParty()
	if alice == "" {
		t.Fatal("missing allocated party id")
	}
	if _, err := client.UpdateByID(ctx, rep.Steps[0].UpdateID, alice); err != nil {
		t.Fatalf("update-by-id: %v", err)
	}

	if err := sb.Stop(); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if err := syscall.Kill(pid, 0); err == nil || !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("process %d still present: %v", pid, err)
	}
	if pg, err := syscall.Getpgid(pid); err == nil {
		t.Fatalf("process group %d still present", pg)
	}
	if err := sandbox.CheckFree(used.List()); err != nil {
		t.Fatalf("ports after stop: %v", err)
	}

	if dir := strings.TrimSpace(os.Getenv("CDX_E5_FIXTURE_DIR")); dir != "" {
		if err := rec.writeFixtures(dir); err != nil {
			t.Fatalf("write fixtures: %v", err)
		}
	}
}

func liveDPM() string {
	if p := strings.TrimSpace(os.Getenv("CDX_DPM")); p != "" {
		if isExec(p) {
			return p
		}
		return ""
	}
	p, err := exec.LookPath("dpm")
	if err != nil {
		return ""
	}
	return p
}

func liveDAR(root string) string {
	if p := strings.TrimSpace(os.Getenv("CDX_SMOKE_DAR")); p != "" {
		if isFile(p) {
			return p
		}
		return ""
	}
	if root == "" {
		return ""
	}
	p := filepath.Join(root, "daml", "m0-smoke", "test", ".daml", "dist", "m0-smoke-test-0.0.1.dar")
	if isFile(p) {
		return p
	}
	return ""
}

func haveJava() bool {
	if _, err := exec.LookPath("java"); err == nil {
		return true
	}
	home := strings.TrimSpace(os.Getenv("JAVA_HOME"))
	return home != "" && isExec(filepath.Join(home, "bin", "java"))
}

func findRepoRoot() string {
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	for d := wd; ; d = filepath.Dir(d) {
		if isFile(filepath.Join(d, "go.mod")) {
			return d
		}
		if d == filepath.Dir(d) {
			return ""
		}
	}
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func isExec(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
}

type liveRec struct {
	Method, Path string
	ReqBody      []byte
	RespBody     []byte
}

type liveRecorder struct {
	base http.RoundTripper
	mu   sync.Mutex
	recs []liveRec
}

func newLiveRecorder() *liveRecorder {
	var base http.RoundTripper
	if dt, ok := http.DefaultTransport.(*http.Transport); ok {
		t := dt.Clone()
		t.Proxy = nil
		base = t
	} else {
		base = &http.Transport{Proxy: nil}
	}
	return &liveRecorder{base: base}
}

func (r *liveRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	var reqBody []byte
	if req.Body != nil {
		b, err := io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
		reqBody = b
		req.Body = io.NopCloser(bytes.NewReader(b))
	}
	resp, err := r.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	var respBody []byte
	if resp.Body != nil {
		b, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
		_ = resp.Body.Close()
		if rerr != nil {
			return nil, rerr
		}
		respBody = b
		resp.Body = io.NopCloser(bytes.NewReader(b))
	}
	path := ""
	if req.URL != nil {
		path = req.URL.Path
	}
	r.mu.Lock()
	r.recs = append(r.recs, liveRec{Method: req.Method, Path: path, ReqBody: reqBody, RespBody: respBody})
	r.mu.Unlock()
	return resp, nil
}

func (r *liveRecorder) exerciseTemplateID() (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rec := range r.recs {
		if rec.Method != http.MethodPost || rec.Path != "/v2/commands/submit-and-wait-for-transaction" {
			continue
		}
		var wrap struct {
			Commands struct {
				Commands []json.RawMessage `json:"commands"`
			} `json:"commands"`
		}
		if json.Unmarshal(rec.ReqBody, &wrap) != nil || len(wrap.Commands.Commands) == 0 {
			continue
		}
		var cmd struct {
			ExerciseCommand struct {
				TemplateID string `json:"templateId"`
				Choice     string `json:"choice"`
			} `json:"ExerciseCommand"`
		}
		if json.Unmarshal(wrap.Commands.Commands[0], &cmd) != nil {
			continue
		}
		if cmd.ExerciseCommand.Choice == "Archive" {
			return cmd.ExerciseCommand.TemplateID, true
		}
	}
	return "", false
}

func (r *liveRecorder) firstAllocatedParty() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rec := range r.recs {
		if rec.Method != http.MethodPost || rec.Path != "/v2/parties" {
			continue
		}
		var out struct {
			PartyDetails struct {
				Party string `json:"party"`
			} `json:"partyDetails"`
		}
		if json.Unmarshal(rec.RespBody, &out) == nil && out.PartyDetails.Party != "" {
			return out.PartyDetails.Party
		}
	}
	return ""
}

func (r *liveRecorder) writeFixtures(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var alloc, submit int
	for _, rec := range r.recs {
		name := fixtureName(rec, &alloc, &submit)
		if name == "" || len(rec.RespBody) == 0 {
			continue
		}
		pretty, err := prettyJSON(rec.RespBody)
		if err != nil {
			pretty = rec.RespBody
		}
		if err := os.WriteFile(filepath.Join(dir, name), pretty, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func fixtureName(rec liveRec, alloc, submit *int) string {
	switch {
	case rec.Method == http.MethodGet && rec.Path == "/v2/state/ledger-end":
		return "ledger-end.json"
	case rec.Method == http.MethodPost && rec.Path == "/v2/parties":
		*alloc++
		if *alloc == 1 {
			return "allocate-party.json"
		}
	case rec.Method == http.MethodPost && rec.Path == "/v2/commands/submit-and-wait-for-transaction":
		*submit++
		if *submit == 1 {
			return "submit-and-wait-for-transaction.json"
		}
		if *submit == 2 {
			return "submit-and-wait-for-transaction-exercise.json"
		}
	case rec.Method == http.MethodPost && rec.Path == "/v2/updates/update-by-id":
		if usesUpdateOneof(rec.RespBody) {
			return "update-by-id-oneof.json"
		}
		return "update-by-id.json"
	}
	return ""
}

func usesUpdateOneof(b []byte) bool {
	var top struct {
		Update json.RawMessage `json:"update"`
	}
	return json.Unmarshal(b, &top) == nil && len(top.Update) > 0
}

func prettyJSON(b []byte) ([]byte, error) {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	out, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}
