// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package junit

import (
	"bytes"
	"encoding/xml"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
)

// wireSuite is a test-only decode target for the XML that [Write]
// produces. It deliberately does not reuse the production
// testsuite type, so these tests keep checking the bytes on the wire
// even if the production types are renamed or reshaped.
type wireSuite struct {
	// Children lists the direct child elements of <testsuite> in
	// document order, so a test can assert which one comes first.
	Children []wireChild `xml:",any"`
}

// wireChild is one direct child element of <testsuite>.
type wireChild struct {
	// XMLName holds the element name, such as "properties" or "testcase".
	XMLName xml.Name
	// Property holds the <property> children when this element is
	// <properties>. It is empty for every other element.
	Property []struct {
		// Name is the property name attribute.
		Name string `xml:"name,attr"`
		// Value is the property value attribute, after XML unescaping.
		Value string `xml:"value,attr"`
	} `xml:"property"`
	// Failure is the <failure> child of a <testcase>, or nil for a pass.
	Failure *struct {
		// Type is the failure type attribute ("fail" or "inconclusive").
		Type string `xml:"type,attr"`
		// Message is the failure message attribute, after XML unescaping.
		Message string `xml:"message,attr"`
		// Body is the text inside the <failure> element.
		Body string `xml:",chardata"`
	} `xml:"failure"`
}

// decodeWire writes suite with [Write] and decodes the result into a
// wireSuite. It fails the test on any write or decode error.
//
// t is the test handle. suite is the input to Write. The result holds
// the decoded document and the raw bytes it was decoded from.
func decodeWire(t *testing.T, suite Suite) (wireSuite, string) {
	t.Helper()
	// buf receives the encoded document.
	var buf bytes.Buffer
	if err := Write(&buf, suite); err != nil {
		t.Fatalf("Write: %v", err)
	}
	// ws is the decoded document.
	var ws wireSuite
	if err := xml.Unmarshal(buf.Bytes(), &ws); err != nil {
		t.Fatalf("decode: %v\n%s", err, buf.String())
	}
	return ws, buf.String()
}

// onlyCase returns the single <testcase> child of ws and fails the test
// when there is not exactly one.
//
// t is the test handle. ws is the decoded document. The result is a
// pointer into ws.Children.
func onlyCase(t *testing.T, ws wireSuite) *wireChild {
	t.Helper()
	// found collects every <testcase> child.
	var found []*wireChild
	for i := range ws.Children {
		if ws.Children[i].XMLName.Local == "testcase" {
			found = append(found, &ws.Children[i])
		}
	}
	if len(found) != 1 {
		t.Fatalf("got %d testcase elements, want 1", len(found))
	}
	return found[0]
}

// TestWriteClaimsScopeFirstChild checks that every suite, including an
// empty one and one with only passing cases, starts with a
// <properties> element holding one claimsScope property whose value is
// claims.Scope byte for byte ("Table-driven test" pattern).
//
// t is the test handle.
func TestWriteClaimsScopeFirstChild(t *testing.T) {
	// suites holds the inputs: no cases, passes only, and a mixed suite
	// written in preserved order.
	suites := map[string]Suite{
		"empty":    {Name: "s"},
		"all pass": {Name: "s", Cases: []Case{{Name: "a", Classname: "c", Outcome: exitcode.OutcomePass}}},
		"mixed":    goldenSuite(),
	}
	for name, suite := range suites {
		ws, raw := decodeWire(t, suite)
		// first is the first child element of <testsuite>.
		if len(ws.Children) == 0 || ws.Children[0].XMLName.Local != "properties" {
			t.Fatalf("%s: first child is not <properties>:\n%s", name, raw)
		}
		// props is the decoded property list of that first child.
		props := ws.Children[0].Property
		if len(props) != 1 || props[0].Name != "claimsScope" || props[0].Value != claims.Scope {
			t.Errorf("%s: properties = %+v, want one claimsScope equal to claims.Scope", name, props)
		}
		if !strings.Contains(raw, `<property name="claimsScope" value="`+claims.Scope+`"></property>`) {
			t.Errorf("%s: raw bytes do not carry claims.Scope verbatim:\n%s", name, raw)
		}
	}
}

// TestWriteFailureTextNeverBlank checks that a failing or inconclusive
// case never has a blank message or body, and that a real reason is
// kept unchanged in both places ("Table-driven test" pattern).
//
// t is the test handle.
func TestWriteFailureTextNeverBlank(t *testing.T) {
	// failText and inconclusiveText are the default wordings, pinned as
	// literals here so a wording change must also change this test.
	const failText, inconclusiveText = "assertion failed", "inconclusive: cdx could not decide"
	// blanks are reasons that are empty, or empty once sanitized or trimmed.
	blanks := []string{"", "   ", "\n\t ", "\x1b[31m\x1b[0m", "\u200b\u2060"}
	// row is one table entry: an outcome and reason in, expected text out.
	type row struct {
		// outcome is the case outcome under test.
		outcome exitcode.Outcome
		// reason is the Case.Reason input.
		reason string
		// wantType is the expected <failure type>.
		wantType string
		// want is the expected message attribute and body text.
		want string
	}
	// rows starts with two real reasons that must pass through unchanged.
	rows := []row{
		{exitcode.OutcomeFail, "real <&\"> reason", "fail", "real <&\"> reason"},
		{exitcode.OutcomeInconclusive, "  keep spaces  ", "inconclusive", "  keep spaces  "},
	}
	for _, b := range blanks {
		rows = append(rows,
			row{exitcode.OutcomeFail, b, "fail", failText},
			row{exitcode.OutcomeInconclusive, b, "inconclusive", inconclusiveText})
	}
	for _, r := range rows {
		ws, raw := decodeWire(t, Suite{Name: "s", Cases: []Case{{Name: "a", Classname: "c", Outcome: r.outcome, Reason: r.reason}}})
		// f is the failure element of the single case.
		f := onlyCase(t, ws).Failure
		if f == nil || f.Type != r.wantType || f.Message != r.want || f.Body != r.want {
			t.Errorf("reason %q: failure = %+v, want type %q and message and body %q\n%s", r.reason, f, r.wantType, r.want, raw)
		}
	}
}

// TestWritePassHasNoFailure checks that a passing case, even one with
// a Reason, gets no <failure> element and so no default text.
//
// t is the test handle.
func TestWritePassHasNoFailure(t *testing.T) {
	ws, raw := decodeWire(t, Suite{Name: "s", Cases: []Case{{Name: "a", Classname: "c", Outcome: exitcode.OutcomePass, Reason: "ignored"}}})
	if onlyCase(t, ws).Failure != nil || strings.Contains(raw, "<failure") {
		t.Errorf("pass case has a failure element:\n%s", raw)
	}
}
