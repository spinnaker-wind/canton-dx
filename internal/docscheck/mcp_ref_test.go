// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

// Generated MCP tool reference and its drift check (milestone M5, slice
// M5-S3b, the MCP part of criterion M5-X3 of ADR 0011: "CLI reference,
// exit codes, schema references, MCP tool reference and error catalog are
// regenerated in memory and equal the committed pages").
//
// docs/reference/mcp-tools.md is generated, never written by hand. The
// generator lives in this test file, so it is test-only and changes no
// runtime behaviour. It runs the production MCP server of
// internal/mcpserver in the test process, on pipes, on a temporary
// workspace with the built-in default policy (see liveMCPTools), sends
// "initialize", "notifications/initialized" and "tools/list" (protocol
// 2025-11-25) to it, and
// renders the page from the tools the live server lists, in the order it
// lists them:
//
//   - an overview table: tool, title, description, read-only annotation;
//   - for every tool: title, description, the annotations (readOnlyHint,
//     idempotentHint, openWorldHint, destructiveHint, title) as the server
//     sends them, and the input schema: type, required arguments, and an
//     argument table (argument, required, type, constraints, description).
//
// The output schema of each tool is not rendered; docs/mcp.md describes
// the results of each tool.
//
// TestMCPToolsReferenceNoDrift regenerates the page in memory and requires
// the committed docs/reference/mcp-tools.md to be byte-for-byte equal. It
// also requires every listed tool name and every input argument name to
// appear in the committed page, and checks that two generations give the
// same bytes.
//
// TestMCPToolsReferencePlantedTwins is the planted failing twin. It
// changes the live tools/list answer or the committed page in memory, one
// defect at a time, and requires mcpRefProblems to report it: a new tool,
// a removed tool, a changed description, title, annotation or input
// argument (new, removed, changed type, constraint or description), a
// changed required list, and any difference of the committed bytes.
//
// Regeneration: when the MCP tools change on purpose, rewrite the page
// with
//
//	CDX_UPDATE_MCP_REF=1 go test ./internal/docscheck -run TestMCPToolsReferenceNoDrift
//
// and commit the result. The variable is read only by this test.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/spinnaker-wind/canton-dx/internal/mcpfs"
	"github.com/spinnaker-wind/canton-dx/internal/mcpserver"
	"io"
	"os"
	"path/filepath"

	"strings"
	"sync"
	"testing"
	"time"
)

// mcpRefRel is the generated page, relative to the repository root.
const mcpRefRel = "docs/reference/mcp-tools.md"

// mcpToolsSource returns the tools array of the live server's tools/list
// answer as JSON bytes. Tests pass the real source; the planted twins wrap
// it to change one thing.
type mcpToolsSource func() ([]byte, error)

// mcpHandshake are the two messages of the handshake protocol family
// (protocol 2025-11-25) that come before tools/list.
const (
	mcpInitRequest   = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"docscheck","version":"0"}}}`
	mcpInitedNotice  = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	mcpListRequestID = `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`
)

// mcpAnswerWait is how long the generator waits for the tools/list answer
// before it gives up, and mcpExitWait how long it waits for the server to
// exit after standard input is closed.
const (
	mcpAnswerWait = 60 * time.Second
	mcpExitWait   = 10 * time.Second
)

// mcpServerMu serializes the in-process sessions, because each one swaps
// the process's os.Stdin and os.Stdout for pipes while it runs.
var mcpServerMu sync.Mutex

// liveMCPTools runs the production MCP server of internal/mcpserver in
// this test process, on pipes, and returns the "tools" array of its
// tools/list answer.
//
// Why in this process and not as a "cdx mcp" child: the cdx mcp command
// installs a kernel confinement (seccomp) before it serves, and on the
// GitHub-hosted runner that confinement refuses to start (exit 2,
// "confinement failed; refusing to start"), which failed PR #398. The
// server itself, mcpserver.Run, is the same code the command runs after
// confinement; it serves on the process's standard input and output
// through the SDK's StdioTransport, which takes os.Stdin and os.Stdout
// when the session connects. So this function points os.Stdin and
// os.Stdout at pipes, starts mcpserver.Run in a goroutine with a fresh
// temporary workspace and the default policy (no policy file), sends
// "initialize", "notifications/initialized" and "tools/list", reads the
// answer with id 2, closes the input pipe and waits for Run to return,
// and restores os.Stdin and os.Stdout. No subprocess, no confinement, and
// no SDK import outside internal/mcpserver.
//
// The waits are bounded by timers. os.Stdin and os.Stdout are restored on
// every path.
func liveMCPTools(t *testing.T) mcpToolsSource {
	t.Helper()
	return func() (tools []byte, err error) {
		mcpServerMu.Lock()
		defer mcpServerMu.Unlock()

		dir, err := os.MkdirTemp("", "cdx-docscheck-mcp-")
		if err != nil {
			return nil, err
		}
		defer func() { _ = os.RemoveAll(dir) }()
		ws, err := mcpfs.Open(dir, mcpfs.SafeReader)
		if err != nil {
			return nil, fmt.Errorf("opening the temporary workspace: %w", err)
		}

		inR, inW, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		outR, outW, err := os.Pipe()
		if err != nil {
			_ = inR.Close()
			_ = inW.Close()
			return nil, err
		}
		oldIn, oldOut := os.Stdin, os.Stdout
		os.Stdin, os.Stdout = inR, outW
		restored := false
		restore := func() {
			if !restored {
				os.Stdin, os.Stdout = oldIn, oldOut
				restored = true
			}
		}
		defer restore()
		defer func() {
			_ = inR.Close()
			_ = inW.Close()
			_ = outR.Close()
			_ = outW.Close()
		}()

		var notices []string
		var noticeMu sync.Mutex
		done := make(chan int, 1)
		go func() {
			done <- mcpserver.Run(context.Background(), mcpserver.Host{
				Workspace: ws,
				Notice: func(line string) {
					noticeMu.Lock()
					notices = append(notices, line)
					noticeMu.Unlock()
				},
			})
		}()
		noticeText := func() string {
			noticeMu.Lock()
			defer noticeMu.Unlock()
			return strings.Join(notices, "; ")
		}

		// lines carries every non-blank line the server writes.
		lines := make(chan []byte, 16)
		go func() {
			sc := bufio.NewScanner(outR)
			sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
			for sc.Scan() {
				if line := bytes.TrimSpace(sc.Bytes()); len(line) > 0 {
					lines <- append([]byte{}, line...)
				}
			}
			close(lines)
		}()

		// finish closes the input pipe, which ends the session, waits with
		// a bound for Run to return, and restores standard input and output.
		finish := func() error {
			_ = inW.Close()
			var code int
			select {
			case code = <-done:
			case <-time.After(mcpExitWait):
				return fmt.Errorf("the in-process MCP server did not stop within %s after its input was closed", mcpExitWait)
			}
			_ = outW.Close()
			restore()
			if code != 0 {
				return fmt.Errorf("the in-process MCP server exited with code %d (notices: %q)", code, noticeText())
			}
			return nil
		}

		for _, msg := range []string{mcpInitRequest, mcpInitedNotice, mcpListRequestID} {
			if _, werr := io.WriteString(inW, msg+"\n"); werr != nil {
				_ = finish()
				return nil, fmt.Errorf("writing to the in-process MCP server: %w", werr)
			}
		}

		var answer []byte
		timer := time.NewTimer(mcpAnswerWait)
		defer timer.Stop()
	wait:
		for {
			select {
			case line, ok := <-lines:
				if !ok {
					break wait
				}
				var env struct {
					ID json.RawMessage `json:"id"`
				}
				if err := json.Unmarshal(line, &env); err != nil {
					continue
				}
				if string(env.ID) == "2" {
					answer = line
					break wait
				}
			case <-timer.C:
				break wait
			}
		}
		ferr := finish()
		if answer == nil {
			return nil, fmt.Errorf("the in-process MCP server gave no tools/list answer within %s (stop: %v, notices: %q)", mcpAnswerWait, ferr, noticeText())
		}
		if ferr != nil {
			return nil, ferr
		}
		resp, err := parseOJSON(answer)
		if err != nil {
			return nil, fmt.Errorf("tools/list answer: %w", err)
		}
		if e := resp.get("error"); e != nil {
			return nil, fmt.Errorf("tools/list answered an error: %s", e.compact())
		}
		listed := resp.get("result").get("tools")
		if listed == nil || listed.kind != 'a' {
			return nil, fmt.Errorf("tools/list answer has no result.tools array: %s", string(answer))
		}
		// Re-encode the tools array with member order kept.
		return []byte(listed.compact()), nil
	}
}

// mcpTool is one listed tool.
type mcpTool struct {
	name string
	doc  *ojson
}

// parseMCPTools parses the tools array.
func parseMCPTools(data []byte) ([]mcpTool, error) {
	arr, err := parseOJSON(data)
	if err != nil {
		return nil, err
	}
	if arr.kind != 'a' {
		return nil, fmt.Errorf("tools is not an array")
	}
	var out []mcpTool
	for i, t := range arr.arr {
		name := t.get("name").text()
		if name == "" {
			return nil, fmt.Errorf("tool %d has no name", i)
		}
		out = append(out, mcpTool{name: name, doc: t})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("tools/list listed no tool")
	}
	return out, nil
}

// hintText returns an annotation as text, or "-" when the server does not
// send it.
func hintText(a *ojson, key string) string {
	v := a.get(key)
	if v == nil {
		return "-"
	}
	return v.text()
}

// renderMCPTools renders the whole page.
func renderMCPTools(tools []mcpTool) string {
	var b strings.Builder
	b.WriteString("# cdx MCP tool reference\n\n")
	b.WriteString("<!-- Generated file. Do not edit by hand. See the note below. -->\n\n")
	b.WriteString("**Who this is for / You will need.** Anyone who connects an MCP client\n")
	b.WriteString("or an AI agent to `cdx mcp` and wants one page that lists every tool the\n")
	b.WriteString("server offers, its annotations and its input arguments. You need a `cdx`\n")
	b.WriteString("build. Reading this page does not contact a ledger or a network.\n\n")
	// Independent security review #399 LOW-1 (fixed in M5-S4): the page used to say it came
	// from "the cdx binary built from this tree" and that "cdx mcp" was
	// started. Since M5-S3b the generator runs the production server
	// mcpserver.Run in this test process (liveMCPTools), so the header
	// names that source. Changing these lines changes the committed page;
	// regenerate it with CDX_UPDATE_MCP_REF=1 (see the file comment).
	b.WriteString("This page is **generated** from the production MCP server in\n")
	b.WriteString("`internal/mcpserver`, the server that `cdx mcp` runs once its confinement\n")
	b.WriteString("is in place. A Go test runs that server inside the test process on a\n")
	b.WriteString("temporary workspace with the built-in default policy, and the page is\n")
	b.WriteString("rendered from its answer to `tools/list`.\n")
	b.WriteString("It is generated, so edits made here are overwritten. The test\n")
	b.WriteString("`TestMCPToolsReferenceNoDrift` in `internal/docscheck/mcp_ref_test.go`\n")
	b.WriteString("regenerates it in memory and fails when the committed page differs. After\n")
	b.WriteString("a deliberate change to the MCP tools, regenerate it with\n")
	b.WriteString("`CDX_UPDATE_MCP_REF=1 go test ./internal/docscheck -run TestMCPToolsReferenceNoDrift`\n")
	b.WriteString("and commit the result.\n\n")
	b.WriteString("A policy file (`cdx mcp --policy FILE`) can only narrow this list; see\n")
	b.WriteString("[mcp.md](../mcp.md) for the policy file, the results of each tool, the\n")
	b.WriteString("tool error codes and the security model.\n\n")

	fmt.Fprintf(&b, "## Tools\n\nThe server lists %d tools.\n\n", len(tools))
	b.WriteString("| Tool | Title | Read-only | Description |\n|---|---|---|---|\n")
	for _, t := range tools {
		fmt.Fprintf(&b, "| [`%s`](#%s) | %s | %s | %s |\n", t.name, mcpAnchor(t.name), mdText(t.doc.get("title").text()), hintText(t.doc.get("annotations"), "readOnlyHint"), mdText(t.doc.get("description").text()))
	}
	b.WriteString("\n")

	for _, t := range tools {
		d := t.doc
		fmt.Fprintf(&b, "## %s\n\n", t.name)
		b.WriteString("| Field | Value |\n|---|---|\n")
		fmt.Fprintf(&b, "| Name | %s |\n", codeSpan(t.name))
		fmt.Fprintf(&b, "| Title | %s |\n", mdText(d.get("title").text()))
		ann := d.get("annotations")
		if ann != nil && ann.kind == 'o' {
			for _, k := range ann.keys {
				fmt.Fprintf(&b, "| Annotation `%s` | %s |\n", k, mdText(ann.obj[k].text()))
			}
		} else {
			b.WriteString("| Annotations | - |\n")
		}
		in := d.get("inputSchema")
		fmt.Fprintf(&b, "| Input type | %s |\n", typeText(in))
		fmt.Fprintf(&b, "| Additional arguments allowed | %s |\n", hintText(in, "additionalProperties"))
		fmt.Fprintf(&b, "| Required arguments | %s |\n\n", codeList(in.get("required").strings()))
		if desc := mdText(d.get("description").text()); desc != "" {
			b.WriteString(desc + "\n\n")
		}
		fmt.Fprintf(&b, "### %s: input arguments\n\n", t.name)
		if in == nil {
			b.WriteString("The tool advertises no input schema.\n\n")
			continue
		}
		writePropertyTable(&b, in)
		for _, n := range nestedPropertyObjects(in) {
			fmt.Fprintf(&b, "#### %s: input arguments of %s\n\n", t.name, n.label)
			writePropertyTable(&b, n.doc)
		}
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

// mcpAnchor returns the GitHub anchor of the heading "## <tool>".
func mcpAnchor(name string) string {
	s := strings.ToLower(name)
	var b strings.Builder
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_':
			b.WriteRune(c)
		case c == ' ':
			b.WriteByte('-')
		}
	}
	return b.String()
}

// mcpRefProblems compares the committed page with the listed tools and
// returns one message per problem: a tool or an input argument that the
// page does not name, and any difference between the committed bytes and
// the regenerated page.
func mcpRefProblems(committed string, tools []mcpTool) []string {
	var problems []string
	gen := renderMCPTools(tools)
	for _, t := range tools {
		if !strings.Contains(committed, codeSpan(t.name)) {
			problems = append(problems, fmt.Sprintf("%s does not name tool %s", mcpRefRel, t.name))
		}
		for _, p := range schemaPropertyNames(t.doc.get("inputSchema")) {
			if !strings.Contains(committed, codeSpan(p)) {
				problems = append(problems, fmt.Sprintf("%s does not name input argument %s of %s", mcpRefRel, p, t.name))
			}
		}
	}
	if committed != gen {
		problems = append(problems, fmt.Sprintf("%s differs from the generated reference (%s); regenerate it with CDX_UPDATE_MCP_REF=1", mcpRefRel, firstDiff(committed, gen)))
	}
	return problems
}

// generateMCPTools lists the tools from src and renders the page.
func generateMCPTools(src mcpToolsSource) (string, []mcpTool, error) {
	data, err := src()
	if err != nil {
		return "", nil, err
	}
	tools, err := parseMCPTools(data)
	if err != nil {
		return "", nil, err
	}
	return renderMCPTools(tools), tools, nil
}

// TestMCPToolsReferenceNoDrift checks the committed page against the live
// tools/list answer of the production MCP server (internal/mcpserver),
// which liveMCPTools runs in this test process; no cdx binary is built or
// started for this page (independent security review #399 LOW-1, wording fixed in M5-S4).
func TestMCPToolsReferenceNoDrift(t *testing.T) {
	src := liveMCPTools(t)
	gen, _, err := generateMCPTools(src)
	if err != nil {
		t.Fatal(err)
	}
	gen2, _, err := generateMCPTools(src)
	if err != nil {
		t.Fatal(err)
	}
	if gen != gen2 {
		t.Fatal("two generations of the MCP tool reference differ; the generator is not deterministic")
	}
	p := filepath.Join(root(t), filepath.FromSlash(mcpRefRel))
	if os.Getenv("CDX_UPDATE_MCP_REF") == "1" {
		if err := os.WriteFile(p, []byte(gen), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s", mcpRefRel)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	_, tools, err := generateMCPTools(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, pr := range mcpRefProblems(string(b), tools) {
		t.Error(pr)
	}
}

// TestMCPToolsReferencePlantedTwins plants one defect at a time in the
// live tools/list answer or in the committed page and requires
// mcpRefProblems to report it. The unplanted case must report nothing.
func TestMCPToolsReferencePlantedTwins(t *testing.T) {
	live := liveMCPTools(t)
	liveData, err := live()
	if err != nil {
		t.Fatal(err)
	}
	tools, err := parseMCPTools(liveData)
	if err != nil {
		t.Fatal(err)
	}
	committed := renderMCPTools(tools)

	editLive := func(t *testing.T, old, repl string) mcpToolsSource {
		t.Helper()
		s, ok := replaceOnce(string(liveData), old, repl)
		if !ok {
			t.Fatalf("plant text %q not found in the tools/list answer", old)
		}
		return func() ([]byte, error) { return []byte(s), nil }
	}
	editPage := func(t *testing.T, old, repl string) string {
		t.Helper()
		s, ok := replaceOnce(committed, old, repl)
		if !ok {
			t.Fatalf("plant text %q not found in the page", old)
		}
		return s
	}

	for _, tc := range []struct {
		name string
		src  func(t *testing.T) mcpToolsSource
		page func(t *testing.T) string
		want []string
	}{
		{name: "unplanted"},
		{
			name: "new tool listed",
			src: func(t *testing.T) mcpToolsSource {
				s := strings.TrimSuffix(string(liveData), "]") + `,{"name":"cdx_planted","title":"Planted","description":"A planted tool.","annotations":{"readOnlyHint":true},"inputSchema":{"type":"object","properties":{"plantedArg":{"type":"string"}}}}]`
				return func() ([]byte, error) { return []byte(s), nil }
			},
			want: []string{"does not name tool cdx_planted", "does not name input argument plantedArg", "differs from the generated reference"},
		},
		{
			name: "tool removed from the list",
			src: func(t *testing.T) mcpToolsSource {
				var arr []json.RawMessage
				if err := json.Unmarshal(liveData, &arr); err != nil {
					t.Fatal(err)
				}
				kept, err := json.Marshal(arr[1:])
				if err != nil {
					t.Fatal(err)
				}
				return func() ([]byte, error) { return kept, nil }
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "changed tool description",
			src: func(t *testing.T) mcpToolsSource {
				return editLive(t, `"description":"Looks up`, `"description":"Planted. Looks up`)
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "changed tool title",
			src: func(t *testing.T) mcpToolsSource {
				return editLive(t, `"title":"Validate a scenario file"`, `"title":"Planted title"`)
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "read-only annotation turned off",
			src:  func(t *testing.T) mcpToolsSource { return editLive(t, `"readOnlyHint":true`, `"readOnlyHint":false`) },
			want: []string{"differs from the generated reference"},
		},
		{
			name: "idempotent annotation removed",
			src:  func(t *testing.T) mcpToolsSource { return editLive(t, `"idempotentHint":true,`, "") },
			want: []string{"differs from the generated reference"},
		},
		{
			name: "new input argument",
			src: func(t *testing.T) mcpToolsSource {
				return editLive(t, `"properties":{"code":{`, `"properties":{"plantedArg":{"type":"string"},"code":{`)
			},
			want: []string{"does not name input argument plantedArg", "differs from the generated reference"},
		},
		{
			name: "input argument removed",
			src: func(t *testing.T) mcpToolsSource {
				return editLive(t, `"stepId":{`, `"stepIdRenamed":{`)
			},
			want: []string{"does not name input argument stepIdRenamed", "differs from the generated reference"},
		},
		{
			name: "changed input argument type",
			src: func(t *testing.T) mcpToolsSource {
				return editLive(t, `"pattern":"^[A-Za-z][A-Za-z0-9_-]{0,63}$","type":"string"`, `"pattern":"^[A-Za-z][A-Za-z0-9_-]{0,63}$","type":"integer"`)
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "changed input argument constraint",
			src:  func(t *testing.T) mcpToolsSource { return editLive(t, `"maxLength":80`, `"maxLength":81`) },
			want: []string{"differs from the generated reference"},
		},
		{
			name: "changed required arguments",
			src: func(t *testing.T) mcpToolsSource {
				return editLive(t, `"required":["report"]`, `"required":["report","stepId"]`)
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "one word edited in the committed page",
			page: func(t *testing.T) string { return editPage(t, "# cdx MCP tool reference", "# cdx MCP tools reference") },
			want: []string{"differs from the generated reference"},
		},
		{
			name: "tool section deleted from the committed page",
			page: func(t *testing.T) string {
				i := strings.Index(committed, "\n## cdx_get_schema\n")
				j := strings.Index(committed, "\n## cdx_inspect_step\n")
				if i < 0 || j < 0 || j < i {
					t.Fatal("tool sections not found")
				}
				return committed[:i] + committed[j:]
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "missing trailing newline",
			page: func(t *testing.T) string { return strings.TrimSuffix(committed, "\n") },
			want: []string{"differs from the generated reference"},
		},
		{
			name: "trailing space added to one line",
			page: func(t *testing.T) string { return editPage(t, "## Tools\n", "## Tools \n") },
			want: []string{"differs from the generated reference"},
		},
		{
			name: "committed page empty",
			page: func(t *testing.T) string { return "" },
			want: []string{"does not name tool", "differs from the generated reference"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := mcpToolsSource(func() ([]byte, error) { return liveData, nil })
			if tc.src != nil {
				src = tc.src(t)
			}
			_, ts, err := generateMCPTools(src)
			if err != nil {
				t.Fatal(err)
			}
			page := committed
			if tc.page != nil {
				page = tc.page(t)
				if page == committed {
					t.Fatal("page plant changed nothing")
				}
			}
			problems := mcpRefProblems(page, ts)
			if len(tc.want) == 0 {
				if len(problems) != 0 {
					t.Errorf("unplanted case reports problems: %q", problems)
				}
				return
			}
			if len(problems) == 0 {
				t.Error("planted defect not reported at all")
			}
			for _, w := range tc.want {
				found := false
				for _, p := range problems {
					if strings.Contains(p, w) {
						found = true
					}
				}
				if !found {
					t.Errorf("planted defect not reported: want a problem containing %q, got %q", w, problems)
				}
			}
		})
	}
}
