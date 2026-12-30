// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package sarif

import (
	"fmt"
	"io"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

// FormatGitHubAnnotations renders GitHub Actions workflow command lines
// (::error / ::warning) for every failed or inconclusive assertion (and
// any run-level teardown violation) in rep. Passing assertions emit
// nothing.
//
// All emitted values are sanitized with sanitize.String and percent-
// escaped according to the GitHub Actions workflow-command grammar so
// untrusted text can never inject a second workflow command or alter
// command parameters.
func FormatGitHubAnnotations(rep artifact.Report, scenarioPath string) string {
	uri := normalizeURI(scenarioPath)
	var b strings.Builder

	emit := func(id, outcome, reason, location string) {
		level := levelForOutcome(outcome)
		if level == "" {
			return
		}
		rule := ruleFor(outcome, reason)
		line := parseLine(location)
		msg := formatMessage(id, outcome, reason)
		fmt.Fprintf(&b, "::%s file=%s,line=%d,title=%s::%s\n",
			level,
			escapeAnnotationProperty(uri),
			line,
			escapeAnnotationProperty(rule.ID),
			escapeAnnotationData(msg),
		)
	}

	for _, a := range rep.Assertions {
		emit(a.ID, a.Outcome, a.Reason, a.Location)
	}
	if td := sanitize.String(strings.TrimSpace(rep.Teardown)); td != "" {
		emit("teardown", "fail", td, "")
	}
	return b.String()
}

// WriteGitHubAnnotations writes FormatGitHubAnnotations(rep, scenarioPath)
// to w. When there are no non-passing assertions, nothing is written.
func WriteGitHubAnnotations(w io.Writer, rep artifact.Report, scenarioPath string) error {
	s := FormatGitHubAnnotations(rep, scenarioPath)
	if s == "" {
		return nil
	}
	_, err := io.WriteString(w, s)
	return err
}

// escapeAnnotationData escapes a GitHub Actions workflow-command message
// body (% -> %25, CR -> %0D, LF -> %0A) after sanitize.String.
func escapeAnnotationData(s string) string {
	s = sanitize.String(s)
	r := strings.NewReplacer(
		"%", "%25",
		"\r", "%0D",
		"\n", "%0A",
	)
	return r.Replace(s)
}

// escapeAnnotationProperty escapes a GitHub Actions workflow-command
// property value (such as file= or title=): it escapes %, CR, LF, ":",
// and "," after sanitize.String.
func escapeAnnotationProperty(s string) string {
	s = sanitize.String(s)
	r := strings.NewReplacer(
		"%", "%25",
		"\r", "%0D",
		"\n", "%0A",
		":", "%3A",
		",", "%2C",
	)
	return r.Replace(s)
}
