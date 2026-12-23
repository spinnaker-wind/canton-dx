// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// dryruncmd_test.go: "cdx dry-run" end to end against a fake JSON Ledger
// API (httptest) driven by the REAL internal/ledger client, with dpm,
// build and boot faked. What only CI or a real sandbox can prove: the
// real dpm build, the real sandbox boot/teardown (loopback check, J4S
// flag, orphan check), and the participant's real answers (slice S9).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/lifecycle"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
)

// fakeAPI is a minimal JSON Ledger API. It records every request and
// refuses any path it does not know (an execute call would be refused
// and recorded, and the test fails on it).
type fakeAPI struct {
	mu         sync.Mutex
	paths      []string
	prepBody   []byte
	end        int64
	moveOnPrep bool
	rejectPrep bool
	syncs      string
	unknown    []string
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paths = append(f.paths, r.Method+" "+r.URL.Path)
	body, _ := io.ReadAll(r.Body)
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == "GET" && r.URL.Path == "/v2/state/ledger-end":
		_ = json.NewEncoder(w).Encode(map[string]int64{"offset": f.end})
	case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v2/dars"):
		_, _ = w.Write([]byte("{}"))
	case r.Method == "POST" && r.URL.Path == "/v2/parties":
		var in struct {
			Hint string `json:"partyIdHint"`
		}
		_ = json.Unmarshal(body, &in)
		_ = json.NewEncoder(w).Encode(map[string]any{"partyDetails": map[string]string{"party": in.Hint + "::1220aa"}})
	case r.Method == "GET" && r.URL.Path == "/v2/state/connected-synchronizers":
		_, _ = w.Write([]byte(f.syncs))
	case r.Method == "POST" && r.URL.Path == "/v2/interactive-submission/prepare":
		f.prepBody = body
		if f.moveOnPrep {
			f.end++
		}
		if f.rejectPrep {
			w.WriteHeader(400)
			_, _ = w.Write(readFixture(nil, "interp-fail-missing-authorization.response.json"))
			return
		}
		_, _ = w.Write(readFixture(nil, "single-actas-v2.response.json"))
	default:
		f.unknown = append(f.unknown, r.Method+" "+r.URL.Path)
		w.WriteHeader(500)
	}
}

// readFixture reads a real S0 fixture (t may be nil inside the server).
func readFixture(t *testing.T, name string) []byte {
	b, err := os.ReadFile(filepath.Join("..", "..", "internal", "prepared", "testdata", "real", "sdk-3.7.4", name))
	if err != nil && t != nil {
		t.Fatal(err)
	}
	return b
}

// dryFixture is a project, a fake dpm and a pipeline over fakeAPI.
type dryFixture struct {
	proj           string
	api            *fakeAPI
	p              dryRunPipeline
	builds, boots  int
	dpmRan         *string
	teardown       error
	stdout, stderr bytes.Buffer
}

func newDryFixture(t *testing.T) *dryFixture {
	root := t.TempDir()
	f := &dryFixture{proj: filepath.Join(root, "proj"), api: &fakeAPI{end: 17, syncs: `{"connectedSynchronizers":[{"synchronizerAlias":"local","synchronizerId":"sandbox::1220ab"}]}`}}
	for _, p := range []string{"daml.yaml", "x.dar"} {
		writeFile(t, filepath.Join(f.proj, p))
	}
	writeFile(t, filepath.Join(root, "bin", "dpm"))
	if err := os.Chmod(filepath.Join(root, "bin", "dpm"), 0o700); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(f.api)
	t.Cleanup(srv.Close)
	client, err := ledger.New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	var env dpmEnv
	env, f.dpmRan = fakeDPMEnv(filepath.Join(root, "bin", "dpm"), "", "version: 1.1.3\n", nil)
	f.p = dryRunPipeline{dpm: env, buildTimeout: 1 << 40, readArgs: safeio.ReadFile,
		getwd: func() (string, error) { return f.proj, nil },
		build: func(context.Context, lifecycle.Config) error { f.builds++; return nil },
		boot: func(ctx context.Context, _ lifecycle.Config, body func(context.Context, *lifecycle.Env) error) error {
			f.boots++
			err := body(ctx, &lifecycle.Env{Ledger: client})
			if f.teardown != nil {
				err = errors.Join(err, &lifecycle.TeardownError{Err: f.teardown})
			}
			return err
		}}
	return f
}

func (f *dryFixture) run(args ...string) int {
	f.stdout.Reset()
	f.stderr.Reset()
	return runDryRunWith(context.Background(), f.p, args, &f.stdout, &f.stderr)
}

func TestDryRunHelp(t *testing.T) {
	f := newDryFixture(t)
	if code := f.run("--help"); code != 0 || !strings.HasPrefix(f.stdout.String(), "usage: cdx dry-run SCENARIO --step ID") || !strings.Contains(f.stdout.String(), "Exit 5 is not used") {
		t.Errorf("help: code %d\n%s", code, f.stdout.String())
	}
	if code := run([]string{"help", "dry-run"}, &f.stdout, &f.stderr); code != 0 {
		t.Errorf("cdx help dry-run: code %d", code)
	}
}

// TestDryRunInvalidInputBeforeBoot: every malformed input is exit 4 and
// nothing ran: dpm was not even probed, no build, no boot.
func TestDryRunInvalidInputBeforeBoot(t *testing.T) {
	cid := "00" + strings.Repeat("ab", 32)
	base := []string{"--dar", "x.dar", "--act-as", "Alice"}
	for name, args := range map[string][]string{
		"endpoint adhoc":     append([]string{"--endpoint", "prod"}, append(base, "--create", "#app:Main:Note")...),
		"endpoint scenario":  {"s.scenario.yaml", "--step", "a", "--endpoint", "x"},
		"endpoint no value":  {"--endpoint"},
		"unknown option":     {"--bogus"},
		"nothing":            {},
		"unqualified create": append(base, "--create", "Main:Note"),
		"injected template":  append(base, "--create", "#app:Main:Note", "x"),
		"bad cid":            append(base, "--exercise", "zz", "--choice", "Archive"),
		"bad choice":         append(base, "--exercise", cid, "--choice", "Arch ive"),
		"no choice":          append(base, "--exercise", cid),
		"choice on create":   append(base, "--create", "#app:Main:Note", "--choice", "X"),
		"both":               append(base, "--create", "#app:Main:Note", "--exercise", cid, "--choice", "C"),
		"no dar":             {"--act-as", "Alice", "--create", "#app:Main:Note"},
		"no act-as":          {"--dar", "x.dar", "--create", "#app:Main:Note"},
		"bad party":          {"--dar", "x.dar", "--act-as", "Al ice", "--create", "#app:Main:Note"},
		"dup party":          {"--dar", "x.dar", "--act-as", "Alice", "--party", "Alice", "--create", "#app:Main:Note"},
		"dup key args":       append(base, "--create", "#app:Main:Note", "--args", `{"a":1,"a":2}`),
		"args not object":    append(base, "--create", "#app:Main:Note", "--args", "[1]"),
		"args escape":        append(base, "--create", "#app:Main:Note", "--args", "@../etc/passwd"),
		"args missing file":  append(base, "--create", "#app:Main:Note", "--args", "@nope.json"),
		"undeclared party":   append(base, "--create", "#app:Main:Note", "--args", `{"o":"$Bob"}`),
		"bad format":         append(base, "--create", "#app:Main:Note", "--format", "xml"),
		"scenario + adhoc":   {"s.scenario.yaml", "--step", "a", "--create", "#app:Main:Note"},
		"step without file":  {"--step", "a"},
		"file without step":  {"s.scenario.yaml"},
		"two files":          {"a.yaml", "b.yaml", "--step", "a"},
	} {
		f := newDryFixture(t)
		if code := f.run(args...); code != 4 {
			t.Errorf("%s: exit %d, want 4\n%s", name, code, f.stderr.String())
		}
		if *f.dpmRan != "" || f.builds != 0 || f.boots != 0 || len(f.api.paths) != 0 {
			t.Errorf("%s: something ran before the refusal (dpm %q, builds %d, boots %d, api %v)", name, *f.dpmRan, f.builds, f.boots, f.api.paths)
		}
		if !strings.HasPrefix(f.stderr.String(), "cdx: dry-run: ") {
			t.Errorf("%s: stderr %q", name, f.stderr.String())
		}
	}
	f := newDryFixture(t)
	f.run("--endpoint", "prod")
	if !strings.Contains(f.stderr.String(), "--endpoint is not supported") {
		t.Errorf("endpoint message: %s", f.stderr.String())
	}
}

func TestDryRunAdhocCreateInterpretable(t *testing.T) {
	f := newDryFixture(t)
	if err := os.WriteFile(filepath.Join(f.proj, "args.json"), []byte(`{"owner":"$Alice","reader":"$Bob","body":"hi"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	code := f.run("--dar", "x.dar", "--act-as", "Alice", "--party", "Bob", "--create", "#m0-smoke-main:Smoke:Note", "--args", "@args.json", "--format", "json")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, f.stderr.String())
	}
	var rep struct {
		Outcome             string          `json:"outcome"`
		Status              string          `json:"status"`
		RequiredAuthorizers []string        `json:"requiredAuthorizers"`
		CostEstimation      json.RawMessage `json:"costEstimation"`
		LedgerEnd           struct{ Before, After int64 }
		Normalized          json.RawMessage `json:"normalized"`
	}
	if err := json.Unmarshal(f.stdout.Bytes(), &rep); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, f.stdout.String())
	}
	if rep.Outcome != "interpretable" || rep.Status != "decoded, hash not verified" || len(rep.CostEstimation) == 0 || rep.LedgerEnd.Before != 17 || rep.LedgerEnd.After != 17 || len(rep.RequiredAuthorizers) != 1 {
		t.Errorf("report: %+v\n%s", rep, f.stdout.String())
	}
	var req struct {
		UserID   string            `json:"userId"`
		ActAs    []string          `json:"actAs"`
		Sync     string            `json:"synchronizerId"`
		Pref     []string          `json:"packageIdSelectionPreference"`
		Scheme   string            `json:"hashingSchemeVersion"`
		Commands []json.RawMessage `json:"commands"`
	}
	if err := json.Unmarshal(f.api.prepBody, &req); err != nil {
		t.Fatal(err)
	}
	if req.Sync != "sandbox::1220ab" || req.Scheme != "HASHING_SCHEME_VERSION_V2" || req.Pref == nil || len(req.Pref) != 0 || req.UserID != ledger.DefaultUserID || len(req.ActAs) != 1 || !strings.HasPrefix(req.ActAs[0], "Alice-") {
		t.Errorf("prepare request: %s", f.api.prepBody)
	}
	if len(req.Commands) != 1 || !strings.Contains(string(req.Commands[0]), `"owner":"Alice-`) || strings.Contains(string(req.Commands[0]), "$Alice") {
		t.Errorf("command not substituted: %s", req.Commands)
	}
	// Ledger end read exactly twice, right around the one prepare.
	var seq []string
	for _, p := range f.api.paths {
		if strings.Contains(p, "ledger-end") || strings.Contains(p, "prepare") {
			seq = append(seq, p)
		}
	}
	if strings.Join(seq, "|") != "GET /v2/state/ledger-end|POST /v2/interactive-submission/prepare|GET /v2/state/ledger-end" {
		t.Errorf("call order: %v", seq)
	}
	if len(f.api.unknown) != 0 {
		t.Errorf("unexpected API calls (execute?): %v", f.api.unknown)
	}
	// Text form.
	if code := f.run("--dar", "x.dar", "--act-as", "Alice", "--party", "Bob", "--create", "#m0-smoke-main:Smoke:Note", "--args", "@args.json"); code != 0 || !strings.Contains(f.stdout.String(), "required authorizers (root actions): [") {
		t.Errorf("text: exit %d\n%s", code, f.stdout.String())
	}
}

func TestDryRunRejectedAndExpectSuccess(t *testing.T) {
	f := newDryFixture(t)
	f.api.rejectPrep = true
	args := []string{"--dar", "x.dar", "--act-as", "Bob", "--create", "#m0-smoke-main:Smoke:Note"}
	if code := f.run(args...); code != 0 || !strings.Contains(f.stdout.String(), "DAML_AUTHORIZATION_ERROR") {
		t.Errorf("rejected: exit %d\n%s%s", code, f.stdout.String(), f.stderr.String())
	}
	if code := f.run(append(args, "--expect-success")...); code != 3 {
		t.Errorf("rejected with --expect-success: exit %d, want 3", code)
	}
	if strings.Contains(f.stdout.String(), "S0Alice::") {
		t.Errorf("the server's cause text (party ids) leaked into the output:\n%s", f.stdout.String())
	}
}

func TestDryRunEnvironmentFailures(t *testing.T) {
	args := []string{"--dar", "x.dar", "--act-as", "Alice", "--create", "#m0-smoke-main:Smoke:Note"}
	f := newDryFixture(t)
	f.api.moveOnPrep = true
	if code := f.run(args...); code != 2 || f.stdout.Len() != 0 || !strings.Contains(f.stderr.String(), "ledger end changed across a prepare call") {
		t.Errorf("ledger end moved: exit %d\nstdout %q\n%s", code, f.stdout.String(), f.stderr.String())
	}
	f = newDryFixture(t)
	f.api.syncs = `{"connectedSynchronizers":[{"synchronizerId":"a::1"},{"synchronizerId":"b::2"}]}`
	if code := f.run(args...); code != 2 || f.api.prepBody != nil {
		t.Errorf("two synchronizers: exit %d, prepare sent %v\n%s", code, f.api.prepBody != nil, f.stderr.String())
	}
	f = newDryFixture(t)
	f.teardown = errors.New("sandbox: ports still bound")
	if code := f.run(args...); code != 2 || !strings.Contains(f.stdout.String(), "interpretable") || !strings.Contains(f.stderr.String(), "did not stop cleanly") {
		t.Errorf("teardown: exit %d\n%s%s", code, f.stdout.String(), f.stderr.String())
	}
}
