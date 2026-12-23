// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpserver

// Tests of the method gate (methods.go, slice S5c, independent security review S5b LOW-2):
//
//   - TestMethodGateUnit calls the middleware directly: an allowed method
//     reaches the next handler, every other method gets the one fixed error
//     and the next handler is never run;
//   - TestMethodGateCoversEverySDKMethod reads the method names out of the
//     SDK's own source (the pinned v1.9.1 in the module cache) and requires
//     that every one is either allowed or listed here as refused, so an SDK
//     upgrade that adds a method is a visible test diff and not a silent
//     new feature;
//   - TestTranscriptRefusedMethods plays whole sessions of the real server
//     in both protocol families and checks the bytes on standard output;
//   - TestTranscriptRecordedFindingsBeforeTheGate pins what the gate cannot
//     reach (see the file comment of methods.go).

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// refusedRequests are the SDK's server-side request methods that the gate
// refuses, each with a params object that is valid for the method's type and
// carries the marker PRIVATE-MARKER in the field the SDK would quote. The
// answer must not contain the marker.
var refusedRequests = map[string]string{
	"completion/complete":      `{"ref":{"type":"ref/prompt","name":"PRIVATE-MARKER"},"argument":{"name":"a","value":"PRIVATE-MARKER"}}`,
	"logging/setLevel":         `{"level":"debug"}`,
	"prompts/list":             `{}`,
	"prompts/get":              `{"name":"PRIVATE-MARKER"}`,
	"resources/list":           `{}`,
	"resources/templates/list": `{}`,
	"resources/read":           `{"uri":"PRIVATE-MARKER"}`,
	"resources/subscribe":      `{"uri":"PRIVATE-MARKER"}`,
	"resources/unsubscribe":    `{"uri":"PRIVATE-MARKER"}`,
	"subscriptions/listen":     `{}`,
}

// refusedNotifications are the SDK's server-side notification methods that
// the gate refuses. A notification has no response, so the transcript proves
// only that the session goes on.
var refusedNotifications = map[string]string{
	"notifications/progress":           `{"progressToken":"PRIVATE-MARKER","progress":1}`,
	"notifications/roots/list_changed": `{}`,
}

// sdkMethodNames returns every method name constant of the SDK's
// mcp/protocol.go (the const block of "method..." and "notification..."
// names), by reading the module's source from the module cache. The module
// directory comes from "go list -m" in the hermetic environment of the
// guards, so nothing is downloaded.
func sdkMethodNames(t *testing.T) []string {
	t.Helper()
	root := moduleRoot(t)
	cmd := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/modelcontextprotocol/go-sdk")
	cmd.Dir = root
	cmd.Env = hermeticEnv(listOpts{tgt: targets[0]})
	dir, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list -m: %v", err)
	}
	src, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(dir)), "mcp", "protocol.go"))
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^\s+(?:method|notification)[A-Za-z]+\s+= "([^"]+)"$`)
	var names []string
	for _, m := range re.FindAllStringSubmatch(string(src), -1) {
		names = append(names, m[1])
	}
	sort.Strings(names)
	return names
}

// gateProblems runs a gate over every allowed method, every SDK method that
// is not allowed, and some names that are not methods at all, and returns
// what is wrong with it: an allowed method that did not reach the next
// handler, or a refused method that did, that returned a result, that
// returned anything but the one fixed error, or whose error repeats the
// method name. An empty result means the gate is correct. The real gate must
// give an empty result and each twin gate below must not.
func gateProblems(t *testing.T, gate mcp.Middleware) []string {
	t.Helper()
	var problems []string
	reached := 0
	next := func(context.Context, string, mcp.Request) (mcp.Result, error) {
		reached++
		return nil, nil
	}
	h := gate(next)
	for method := range allowedMethods {
		before := reached
		if _, err := h(context.Background(), method, nil); err != nil || reached != before+1 {
			problems = append(problems, "allowed method "+method+" did not reach the handler")
		}
	}
	// Refused: every SDK method that is not allowed, plus names that are not
	// methods at all (empty, odd case, near misses of allowed names, a
	// path-like and a marker string).
	var refused []string
	for _, m := range sdkMethodNames(t) {
		if !allowedMethods[m] {
			refused = append(refused, m)
		}
	}
	refused = append(refused, "", "Initialize", "initialize ", "tools/list/", "tools", "ping2", "notifications/initialized2", "PRIVATE-MARKER", "tools/call\x00")
	if len(refused) < 20 {
		problems = append(problems, "the SDK scan found too few method names: "+strconv.Itoa(len(refused)))
	}
	for _, method := range refused {
		before := reached
		res, err := h(context.Background(), method, nil)
		switch je, ok := err.(*jsonrpc.Error); {
		case reached != before:
			problems = append(problems, "refused method "+strconv.Quote(method)+" reached the handler")
		case res != nil:
			problems = append(problems, "refused method "+strconv.Quote(method)+" returned a result")
		case !ok || je != errMethodRefused:
			problems = append(problems, "refused method "+strconv.Quote(method)+" did not get the fixed error")
		case method != "" && strings.Contains(je.Message, method):
			problems = append(problems, "the error repeats the method "+strconv.Quote(method))
		}
	}
	return problems
}

func TestMethodGateUnit(t *testing.T) {
	if p := gateProblems(t, methodGate()); len(p) != 0 {
		t.Errorf("the method gate is wrong: %q", p)
	}
	if errMethodRefused.Code != -32600 || errMethodRefused.Message != "method not supported" || errMethodRefused.Data != nil {
		t.Errorf("the fixed error changed: %+v", errMethodRefused)
	}
}

// TestMethodGateTwins is the failing twin: four wrong gates, each of which
// gateProblems must report. If one came back clean, the check above would
// prove nothing.
func TestMethodGateTwins(t *testing.T) {
	wrap := func(allow func(string) bool, fail func(method string) error) mcp.Middleware {
		return func(next mcp.MethodHandler) mcp.MethodHandler {
			return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
				if allow(method) {
					return next(ctx, method, req)
				}
				return nil, fail(method)
			}
		}
	}
	twins := map[string]mcp.Middleware{
		// No gate at all: the S5b behaviour.
		"allow everything": wrap(func(string) bool { return true }, nil),
		// A deny-list of the two families the independent security reviewer named, which misses
		// completion/complete, logging/setLevel, subscriptions/listen, ...
		"deny-list of prompts and resources only": wrap(func(m string) bool {
			return !strings.HasPrefix(m, "prompts/") && !strings.HasPrefix(m, "resources/")
		}, func(string) error { return errMethodRefused }),
		// A gate that answers with a message that repeats the method.
		"error repeats the method": wrap(func(m string) bool { return allowedMethods[m] },
			func(m string) error { return &jsonrpc.Error{Code: -32600, Message: "method not supported: " + m} }),
		// A gate that is too strict: it refuses initialize.
		"refuses initialize": wrap(func(m string) bool { return allowedMethods[m] && m != "initialize" },
			func(string) error { return errMethodRefused }),
	}
	for name, gate := range twins {
		if len(gateProblems(t, gate)) == 0 {
			t.Errorf("twin %q was not caught", name)
		}
	}
}

func TestMethodGateCoversEverySDKMethod(t *testing.T) {
	// The method names of the SDK that a SERVER may receive. Everything else
	// in the SDK's list is either a name the server only sends
	// (notifications/message, notifications/*/list_changed, ...) or a
	// client-side request (roots/list, sampling/createMessage,
	// elicitation/create). Those never reach a server's middleware: the SDK
	// answers an unknown inbound method itself (recorded finding F2).
	serverReceives := map[string]bool{}
	for m := range allowedMethods {
		serverReceives[m] = true
	}
	for m := range refusedRequests {
		serverReceives[m] = true
	}
	for m := range refusedNotifications {
		serverReceives[m] = true
	}
	sendOnlyOrClientSide := map[string]bool{
		"roots/list": true, "sampling/createMessage": true, "elicitation/create": true,
		"notifications/elicitation/complete": true, "notifications/message": true,
		"notifications/prompts/list_changed": true, "notifications/resources/list_changed": true,
		"notifications/resources/updated": true, "notifications/tools/list_changed": true,
		"notifications/subscriptions/acknowledged": true,
	}
	for _, m := range sdkMethodNames(t) {
		if !serverReceives[m] && !sendOnlyOrClientSide[m] {
			t.Errorf("the SDK has a method %q that this test and the gate do not know: decide whether it is allowed or refused and list it", m)
		}
	}
	for m := range allowedMethods {
		found := false
		for _, n := range sdkMethodNames(t) {
			found = found || n == m
		}
		if !found {
			t.Errorf("allowed method %q is not an SDK method name any more", m)
		}
	}
}

// sortedKeys returns the keys of m in order, so a transcript is the same on
// every run.
func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// wantRefused is the exact JSON error object every refused request gets.
const wantRefused = `{"code":-32600,"message":"method not supported"}`

// refusedAnswerProblem returns what is wrong with the answer line of a
// refused request, or "": it must be the exact fixed error object, no
// result, and no marker.
func refusedAnswerProblem(line string) string {
	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		return "not JSON"
	}
	got, _ := json.Marshal(m["error"])
	switch {
	case m["result"] != nil:
		return "the request was answered with a result"
	case string(got) != wantRefused:
		return "the error is not the fixed error: " + string(got)
	case strings.Contains(line, "PRIVATE-MARKER"):
		return "the answer repeats the input"
	}
	return ""
}

// checkRefusedAnswer requires the exact fixed error and no marker.
func checkRefusedAnswer(t *testing.T, method, line string) {
	t.Helper()
	if p := refusedAnswerProblem(line); p != "" {
		t.Errorf("%s: %s: %s", method, p, line)
	}
}

// TestRefusedAnswerTwins feeds the answer check the three answers the
// S5b server gave to such requests (an empty list; the SDK's quoting
// "prompt" and "resource" errors; the SDK's quoting "method not found") and
// requires each to be reported.
func TestRefusedAnswerTwins(t *testing.T) {
	for _, line := range []string{
		`{"jsonrpc":"2.0","id":1,"result":{"resources":[]}}`,
		`{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"unknown prompt \"PRIVATE-MARKER\""}}`,
		`{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"Resource not found","data":{"uri":"PRIVATE-MARKER"}}}`,
		`{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"method not found: \"x\""}}`,
	} {
		if refusedAnswerProblem(line) == "" {
			t.Errorf("twin was not caught: %s", line)
		}
	}
	if refusedAnswerProblem(`{"jsonrpc":"2.0","id":1,"error":{"code":-32600,"message":"method not supported"}}`) != "" {
		t.Error("the correct answer was reported")
	}
}

func TestTranscriptRefusedMethods(t *testing.T) {
	t.Run("handshake family", func(t *testing.T) {
		msgs := []string{msgInit25, msgInited}
		var order []string
		id := 10
		for _, m := range sortedKeys(refusedRequests) {
			id++
			order = append(order, m)
			msgs = append(msgs, `{"jsonrpc":"2.0","id":`+strconv.Itoa(id)+`,"method":"`+m+`","params":`+refusedRequests[m]+`}`)
		}
		for _, m := range sortedKeys(refusedNotifications) {
			msgs = append(msgs, `{"jsonrpc":"2.0","method":"`+m+`","params":`+refusedNotifications[m]+`}`)
		}
		// The session must be alive and fully working after every refusal.
		msgs = append(msgs, msgList, callMsg(2000, "cdx_get_schema", `{"name":"report.v1"}`, ""))
		out := session(t, msgs...)
		if len(out) != 1+len(order)+2 {
			t.Fatalf("%d answers, want %d: %q", len(out), 1+len(order)+2, out)
		}
		for i, m := range order {
			checkRefusedAnswer(t, m, out[1+i])
		}
		if got := toolNames(t, resultOf(decode(t, out[1+len(order)]))); !reflect.DeepEqual(got, wantTools) {
			t.Errorf("tools/list after the refusals: %q", got)
		}
		checkCall(t, out[len(out)-1], false)
	})
	t.Run("stateless family", func(t *testing.T) {
		msgs := []string{`{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{` + metaOK + `}}`}
		var order []string
		id := 10
		for _, m := range []string{"prompts/list", "prompts/get", "resources/list", "resources/read", "completion/complete", "resources/templates/list"} {
			id++
			order = append(order, m)
			// The request's own params object plus the per-request _meta.
			params := strings.TrimSuffix(refusedRequests[m], "}")
			if params != "{" {
				params += ","
			}
			msgs = append(msgs, `{"jsonrpc":"2.0","id":`+strconv.Itoa(id)+`,"method":"`+m+`","params":`+params+metaOK+"}}")
		}
		msgs = append(msgs, `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{`+metaOK+`}}`)
		out := session(t, msgs...)
		if len(out) != 1+len(order)+1 {
			t.Fatalf("%d answers: %q", len(out), out)
		}
		for i, m := range order {
			checkRefusedAnswer(t, m, out[1+i])
		}
		if got := toolNames(t, resultOf(decode(t, out[len(out)-1]))); !reflect.DeepEqual(got, wantTools) {
			t.Errorf("tools/list after the refusals: %q", got)
		}
	})
}

// TestTranscriptRecordedFindingsBeforeTheGate pins the answers the SDK
// produces BEFORE it runs the middleware, which can still quote the caller
// (design note 20.7, findings F1 to F4). They are pinned as they are, so an
// SDK change that fixes one fails here and the note is updated. Each probe
// carries the marker PRIVATE-MARKER and the test records whether the answer
// repeats it.
func TestTranscriptRecordedFindingsBeforeTheGate(t *testing.T) {
	probes := []struct {
		name  string
		msgs  []string
		code  float64
		quote bool
	}{
		{"F1 a request before the handshake quotes the method", []string{`{"jsonrpc":"2.0","id":1,"method":"PRIVATE-MARKER/x"}`}, -32600, true},
		{"F2 an unknown method quotes the method", []string{msgInit25, msgInited, `{"jsonrpc":"2.0","id":2,"method":"PRIVATE-MARKER/x"}`}, -32601, true},
		{"F3 params of the wrong JSON type quote the params", []string{msgInit25, msgInited, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":"PRIVATE-MARKER"}`}, -32602, true},
		{"F4 an unsupported requested protocol version quotes the version", []string{`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"PRIVATE-MARKER"}}}`}, -32022, true},
	}
	for _, p := range probes {
		t.Run(p.name, func(t *testing.T) {
			out := session(t, p.msgs...)
			line := out[len(out)-1]
			e := errorOf(decode(t, line))
			if e == nil || e["code"] != p.code || strings.Contains(line, "PRIVATE-MARKER") != p.quote {
				t.Errorf("answer %s: want code %v and quoting %v", line, p.code, p.quote)
			}
		})
	}
}

// TestTranscriptRefusedNotificationsAreSilent pins owner decision D2 on the
// wire: a refused notification is dropped without any response. The session
// sends each notification, then a ping with a known id, and the answers must
// be exactly the pings, in order, with their ids and the empty result. If the
// gate (or the SDK on its behalf) wrote any line for a notification, the
// line count or an id would be off. notifications/cancelled is allowed and
// must be silent too, for a request id that does not exist.
func TestTranscriptRefusedNotificationsAreSilent(t *testing.T) {
	msgs := []string{msgInit25, msgInited}
	var want []int
	id := 100
	send := func(notification string) {
		msgs = append(msgs, notification)
		id++
		want = append(want, id)
		msgs = append(msgs, `{"jsonrpc":"2.0","id":`+strconv.Itoa(id)+`,"method":"ping"}`)
	}
	for _, m := range sortedKeys(refusedNotifications) {
		send(`{"jsonrpc":"2.0","method":"` + m + `","params":` + refusedNotifications[m] + `}`)
		// Without params, and with params of the wrong type: both must
		// stay silent too.
		send(`{"jsonrpc":"2.0","method":"` + m + `"}`)
		send(`{"jsonrpc":"2.0","method":"` + m + `","params":"PRIVATE-MARKER"}`)
	}
	send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":99,"reason":"PRIVATE-MARKER"}}`)
	send(`{"jsonrpc":"2.0","method":"PRIVATE-MARKER/unknown-notification"}`)
	out := session(t, msgs...)
	if p := silenceProblem(out, want); p != "" {
		t.Error(p)
	}
}

// silenceProblem checks the standard output of the session above: the
// initialize answer, then exactly one answer per ping, in order, with the
// ping's id, an empty result and no marker. It returns the first problem or
// "".
func silenceProblem(out []string, want []int) string {
	if len(out) != 1+len(want) {
		return "wrong number of lines on standard output: " + strconv.Itoa(len(out)) + " for " + strconv.Itoa(1+len(want)) + " expected"
	}
	for i, wantID := range want {
		var m map[string]any
		if err := json.Unmarshal([]byte(out[1+i]), &m); err != nil {
			return "not JSON: " + out[1+i]
		}
		if m["id"] != float64(wantID) || m["error"] != nil || m["result"] == nil || strings.Contains(out[1+i], "PRIVATE-MARKER") {
			return "ping " + strconv.Itoa(wantID) + ": answer " + out[1+i]
		}
	}
	return ""
}

// TestSilenceTwins is the failing twin of the silence check: an extra line
// (a response to a notification), a line with the wrong id (the answer to a
// notification taking the place of a ping's), an error answer and an echoed
// marker must each be reported.
func TestSilenceTwins(t *testing.T) {
	ok := []string{`{"result":{}}`, `{"jsonrpc":"2.0","id":101,"result":{}}`, `{"jsonrpc":"2.0","id":102,"result":{}}`}
	if p := silenceProblem(ok, []int{101, 102}); p != "" {
		t.Fatalf("the correct transcript was reported: %s", p)
	}
	for name, out := range map[string][]string{
		"an extra line":    {ok[0], `{"jsonrpc":"2.0","error":{"code":-32600,"message":"method not supported"}}`, ok[1], ok[2]},
		"a wrong id":       {ok[0], `{"jsonrpc":"2.0","id":7,"error":{"code":-32600,"message":"x"}}`, ok[2]},
		"an error answer":  {ok[0], `{"jsonrpc":"2.0","id":101,"error":{"code":-32600,"message":"x"}}`, ok[2]},
		"an echoed marker": {ok[0], `{"jsonrpc":"2.0","id":101,"result":{"m":"PRIVATE-MARKER"}}`, ok[2]},
		"a missing answer": {ok[0], ok[1]},
	} {
		if silenceProblem(out, []int{101, 102}) == "" {
			t.Errorf("twin %q was not caught", name)
		}
	}
}
