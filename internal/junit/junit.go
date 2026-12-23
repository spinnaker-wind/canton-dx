// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package junit

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

// Size caps applied to every suite before encoding. Exceeding a cap
// returns safeio.ErrTooLarge (CLI maps this to exit 4). These bounds
// exist so a huge or attacker-shaped suite cannot blow the writer or
// a CI log.
const (
	// MaxCases is the maximum number of test cases in one suite.
	MaxCases = 10000
	// MaxFieldBytes is the maximum length of the suite name and of
	// each case Name, Classname, and Reason, in bytes.
	MaxFieldBytes = 8 << 10
	// MaxWriteBytes is the maximum size of the encoded XML, shared
	// with safeio so a file write and an io.Writer write use the same cap.
	MaxWriteBytes = safeio.MaxWriteBytes
	// SuiteName is the default <testsuite name> so cdx output can
	// sit beside "dpm trace test" in one job. Write
	// uses it only when Suite.Name is empty.
	SuiteName = "cdx"
)

// Case is one test case in a JUnit suite. The runner uses Name as
// the step id and Classname as the scenario name.
type Case struct {
	// Name is the <testcase name> attribute, typically a step id.
	Name string
	// Classname is the <testcase classname> attribute, typically a
	// scenario name. Write's default sort keys on this field first.
	Classname string
	// Outcome is pass, fail, or inconclusive. Any other value is
	// rejected by Write so a typo cannot be silently dropped.
	Outcome exitcode.Outcome
	// Reason is the failure message. It is ignored for a passing case
	// and sanitized before it is written as the message attribute and
	// as the <failure> body. A blank Reason on a failing case is
	// replaced by a default text (see wording.go).
	Reason string
}

// Suite is a JUnit test suite. Write sorts cases by classname, then
// name, unless PreserveOrder is set.
type Suite struct {
	// Name is the <testsuite name> attribute. Empty means SuiteName.
	Name string
	// Cases are the test cases. Write clones this slice; the caller
	// can mutate it after Write returns.
	Cases []Case
	// PreserveOrder, when true, writes cases in the slice's existing
	// order instead of sorting by classname then name. The runner
	// sets this so a scenario's JUnit report follows step execution
	// order. The default false keeps existing golden tests
	// and TestWriteOrderIndependent unchanged.
	PreserveOrder bool
}

// testsuite is the XML encoding of a Suite. It exists only as a
// marshal target; callers never construct it directly.
type testsuite struct {
	// XMLName forces the element name "testsuite".
	XMLName xml.Name `xml:"testsuite"`
	// Name is the suite name attribute.
	Name string `xml:"name,attr"`
	// Tests is the number of cases, including passes and failures.
	Tests int `xml:"tests,attr"`
	// Failures counts fail and inconclusive cases (never skipped).
	Failures int `xml:"failures,attr"`
	// Properties is written before every testcase so a reader sees
	// the claims scope first. It holds exactly one property.
	Properties properties `xml:"properties"`
	// Cases are the encoded testcase elements, in write order.
	Cases []testcase `xml:"testcase"`
}

// properties is the XML encoding of the suite's <properties> element.
type properties struct {
	// Items are the <property> children, in write order.
	Items []property `xml:"property"`
}

// property is one <property name value> element.
type property struct {
	// Name is the property key, such as scopePropertyName.
	Name string `xml:"name,attr"`
	// Value is the property text. For claimsScope it is claims.Scope.
	Value string `xml:"value,attr"`
}

// testcase is the XML encoding of a Case.
type testcase struct {
	// Classname is the classname attribute, already sanitized.
	Classname string `xml:"classname,attr"`
	// Name is the name attribute, already sanitized.
	Name string `xml:"name,attr"`
	// Failure is present for fail and inconclusive outcomes.
	Failure *failure `xml:"failure,omitempty"`
}

// failure is the XML body of a failing or inconclusive case.
type failure struct {
	// Type is "fail" or "inconclusive".
	Type string `xml:"type,attr"`
	// Message is the sanitized reason, or a default when it is blank.
	Message string `xml:"message,attr"`
	// Text is the same text as Message, written as the element body so
	// tools that show only the body (not the attribute) still show it.
	Text string `xml:",chardata"`
}

// failureText returns the sanitized reason, or fallback when the
// sanitized reason is empty or only whitespace, so a failure is never
// written with a blank message. A non-blank reason is returned
// unchanged, including any leading or trailing spaces.
//
// reason is the caller's Case.Reason. fallback is the default wording
// for the outcome. The result is never blank.
func failureText(reason, fallback string) string {
	// clean is reason after control and invisible characters are removed.
	clean := sanitize.String(reason)
	if strings.TrimSpace(clean) == "" {
		return fallback
	}
	return clean
}

// checkCaps enforces MaxCases and MaxFieldBytes on the in-memory
// suite before any XML is produced. It does not inspect the encoded
// size; Write checks MaxWriteBytes after encoding.
func checkCaps(suite Suite) error {
	if len(suite.Cases) > MaxCases {
		return fmt.Errorf("%w: %d cases (max %d)", safeio.ErrTooLarge, len(suite.Cases), MaxCases)
	}
	if len(suite.Name) > MaxFieldBytes {
		return fmt.Errorf("%w: suite name", safeio.ErrTooLarge)
	}
	for _, c := range suite.Cases {
		if len(c.Name) > MaxFieldBytes || len(c.Classname) > MaxFieldBytes || len(c.Reason) > MaxFieldBytes {
			return fmt.Errorf("%w: case field", safeio.ErrTooLarge)
		}
	}
	return nil
}

// byClassThenName is the default Write order: classname ascending,
// then name ascending, with equal keys left in their original
// relative order (SortStableFunc).
func byClassThenName(a, b Case) int {
	if a.Classname != b.Classname {
		if a.Classname < b.Classname {
			return -1
		}
		return 1
	}
	if a.Name != b.Name {
		if a.Name < b.Name {
			return -1
		}
		return 1
	}
	return 0
}

// Write encodes suite as deterministic JUnit XML to w.
// The first child of <testsuite> is a <properties> element holding
// claims.Scope as the claimsScope property; callers cannot change it.
// A fail or inconclusive case with a blank Reason gets a default text,
// so a failure is never written with a blank message.
// Inconclusive cases are reported as <failure type="inconclusive">, never as skipped.
// The output has no timestamps, durations, or skipped attributes.
// When PreserveOrder is false (the default), cases are sorted by
// classname then name so the bytes do not depend on input order.
// When PreserveOrder is true, cases are written in slice order.
// Fields are passed through sanitize.String. A cap violation returns
// safeio.ErrTooLarge. The caller's Cases slice is not modified.
func Write(w io.Writer, suite Suite) error {
	if err := checkCaps(suite); err != nil {
		return err
	}
	cases := slices.Clone(suite.Cases)
	if !suite.PreserveOrder {
		slices.SortStableFunc(cases, byClassThenName)
	}

	name := suite.Name
	if name == "" {
		name = SuiteName
	}
	out := testsuite{
		Name:  sanitize.String(name),
		Tests: len(cases),
		// The scope is a package constant, never caller input, so it is
		// not passed through sanitize and cannot be overridden.
		Properties: properties{Items: []property{{Name: scopePropertyName, Value: claims.Scope}}},
		Cases:      make([]testcase, 0, len(cases)),
	}
	for _, c := range cases {
		tc := testcase{
			Classname: sanitize.String(c.Classname),
			Name:      sanitize.String(c.Name),
		}
		switch c.Outcome {
		case exitcode.OutcomePass:
			// no body
		case exitcode.OutcomeFail:
			out.Failures++
			text := failureText(c.Reason, defaultFailText)
			tc.Failure = &failure{Type: "fail", Message: text, Text: text}
		case exitcode.OutcomeInconclusive:
			out.Failures++
			text := failureText(c.Reason, defaultInconclusiveText)
			tc.Failure = &failure{Type: "inconclusive", Message: text, Text: text}
		default:
			return fmt.Errorf("junit: unrecognized outcome %q for case %q", c.Outcome, c.Name)
		}
		out.Cases = append(out.Cases, tc)
	}

	var buf bytes.Buffer
	if _, err := buf.WriteString(xml.Header); err != nil {
		return err
	}
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	if err := enc.Encode(out); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	if _, err := buf.WriteString("\n"); err != nil {
		return err
	}
	if buf.Len() > MaxWriteBytes {
		return fmt.Errorf("%w: encoded %d bytes (max %d)", safeio.ErrTooLarge, buf.Len(), MaxWriteBytes)
	}
	_, err := w.Write(buf.Bytes())
	return err
}

// WriteFile writes the suite to path using a 0600 temp file, fsync and
// rename, confined with os.Root. The path must not contain "..", be a
// symlink, or otherwise escape the destination directory.
// The output directory must be trusted; --junit paths must never come
// from scenario files (see docs/output-paths.md).
func WriteFile(path string, suite Suite) error {
	var buf bytes.Buffer
	if err := Write(&buf, suite); err != nil {
		return err
	}
	return safeio.WriteFile(path, buf.Bytes())
}
