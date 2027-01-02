// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package darinit

// Explicit template selection for "cdx init --template Module:Template".
//
// Without --template, RenderScenarioDetailed keeps its existing selection
// and output unchanged. With --template, this file selects exactly the
// named template in the DAR's main package. It never falls back to a
// different template. A malformed name, an unknown template, or a template
// whose fields cannot be filled returns an error, and the caller writes no
// file.

import (
	"fmt"
	"strings"
	"unicode"
)

// maxListedTemplates caps how many template names an error lists.
const maxListedTemplates = 8

// renderSelectedTemplate renders a starter scenario for opts.Template.
// darRel is already validated and name is already normalized.
func renderSelectedTemplate(sum *Summary, darRel, name string, opts Options) (*RenderResult, error) {
	want := opts.Template
	shown := sanitizeTemplate(want)
	if strings.TrimSpace(want) == "" {
		return nil, fmt.Errorf("%w: --template needs a template name as Module:Template", ErrInvalidTemplate)
	}
	module, template, ok := splitTemplateSelector(want)
	if !ok {
		return nil, fmt.Errorf("%w: --template %q must be Module:Template, an exact module and template name in the DAR's main package", ErrInvalidTemplate, shown)
	}
	qualified := module + ":" + template
	var matches []Template
	for _, t := range sum.Templates {
		if t.QualifiedName() == qualified {
			matches = append(matches, t)
		}
	}
	if len(matches) == 0 {
		return nil, fmt.Errorf("%w: template %q was not found in the DAR's main package%s", ErrInvalidTemplate, shown, availableTemplates(sum))
	}
	if len(matches) > 1 {
		return nil, fmt.Errorf("%w: template %q matches more than one template in the DAR's main package", ErrInvalidTemplate, shown)
	}
	selected := matches[0]

	// A template the original decoder treats as simple is rendered by the
	// original renderer, with the summary narrowed to that one template so
	// the original picker cannot choose another. Arguments and party names
	// then match the output that renderer already produces for it.
	if !selected.HasComplexFields() {
		only := *sum
		only.Templates = []Template{selected}
		res, err := RenderScenarioDetailed(&only, darRel, Options{Name: name})
		if err != nil {
			return nil, err
		}
		res.Skipped = nil
		return res, nil
	}

	plan, why := planTemplate(sum, selected)
	if why != "" {
		return nil, fmt.Errorf("%w: template %s cannot be filled: %s", ErrNoScaffoldableTemplate, selected.QualifiedName(), why)
	}
	var skipped []Template
	reasons := map[string]string{}
	for _, t := range sum.Templates {
		if t.QualifiedName() == selected.QualifiedName() {
			continue
		}
		if _, reason := planTemplate(sum, t); reason != "" {
			skipped = append(skipped, t)
			reasons[t.QualifiedName()] = reason
		}
	}
	return renderStructuredPrimary(sum, darRel, name, plan, skipped, reasons), nil
}

// splitTemplateSelector accepts exactly Module:Template. Both parts must
// match the identifier grammar used when decoding the archive. A bare
// template name, extra colons, surrounding whitespace, or control
// characters are rejected.
func splitTemplateSelector(s string) (string, string, bool) {
	if strings.Count(s, ":") != 1 {
		return "", "", false
	}
	module, template, _ := strings.Cut(s, ":")
	if !identPattern.MatchString(module) || !identPattern.MatchString(template) {
		return "", "", false
	}
	if len(module) > MaxIdentifierBytes || len(template) > MaxIdentifierBytes {
		return "", "", false
	}
	return module, template, true
}

// sanitizeTemplate removes control characters from a user-supplied
// template selector before it is included in an error message.
func sanitizeTemplate(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) {
			b.WriteByte('?')
			continue
		}
		b.WriteRune(r)
	}
	out := b.String()
	if len(out) > 128 {
		out = out[:128]
	}
	return out
}

// availableTemplates lists up to maxListedTemplates main-package template
// names for an unknown-template error.
func availableTemplates(sum *Summary) string {
	if len(sum.Templates) == 0 {
		return ""
	}
	names := make([]string, 0, len(sum.Templates))
	for _, t := range sum.Templates {
		names = append(names, t.QualifiedName())
	}
	extra := 0
	if len(names) > maxListedTemplates {
		extra = len(names) - maxListedTemplates
		names = names[:maxListedTemplates]
	}
	msg := "; available templates: " + strings.Join(names, ", ")
	if extra > 0 {
		msg += fmt.Sprintf(" and %d more", extra)
	}
	return msg
}
