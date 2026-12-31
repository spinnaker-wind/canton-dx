// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package darinit

// renderStructured handles DARs where at least one template has fields the
// original decoder classified as complex. When the chosen template is one
// the original code would also have chosen and no complex template became
// scaffoldable, it returns handled=false so the original renderer produces
// byte-identical output.

import (
	"fmt"
	"strings"
)

func anyComplex(ts []Template) bool {
	for _, t := range ts {
		if t.HasComplexFields() {
			return true
		}
	}
	return false
}

// partyScore counts top-level Party fields, with 0 mapped to 999, as the
// original picker does.
func partyScore(t Template) int {
	n := 0
	for _, f := range t.Fields {
		if f.Kind == KindParty {
			n++
		}
	}
	if n == 0 {
		return 999
	}
	return n
}

func renderStructured(sum *Summary, darRel, name string) (*RenderResult, bool, error) {
	plans := map[string]*templatePlan{}
	reasons := map[string]string{}
	var skipped []Template
	var best *templatePlan
	for _, t := range sum.Templates {
		p, why := planTemplate(sum, t)
		if why != "" {
			reasons[t.QualifiedName()] = why
			skipped = append(skipped, t)
			continue
		}
		plans[t.QualifiedName()] = p
		if best == nil {
			best = p
			continue
		}
		// Choose the template with the fewest top-level Party fields
		// (none counts as 999), as the original picker did among the
		// templates it could scaffold. On a tie, prefer a template the
		// original code could scaffold, then keep the earlier one, so a
		// previously chosen template stays chosen whenever its score is
		// not worse.
		bt, pt := best.tmpl, p.tmpl
		if partyScore(pt) < partyScore(bt) {
			best = p
		} else if partyScore(pt) == partyScore(bt) && bt.HasComplexFields() && !pt.HasComplexFields() {
			best = p
		}
	}
	if best == nil {
		var names []string
		for _, t := range skipped {
			names = append(names, t.QualifiedName()+" (cannot fill: "+reasons[t.QualifiedName()]+")")
		}
		return nil, true, fmt.Errorf("%w: every template has fields cdx init cannot fill with a starter value: %s; write the scenario by hand", ErrNoScaffoldableTemplate, strings.Join(names, "; "))
	}
	if !best.tmpl.HasComplexFields() && len(skipped) == countComplex(sum.Templates) {
		// Nothing new became scaffoldable and the primary is unchanged.
		return nil, false, nil
	}
	if !best.tmpl.HasComplexFields() {
		// Primary unchanged, but the skipped list shrinks. Render with the
		// original renderer after hiding newly scaffoldable templates from
		// the skipped list is not possible without changing it, so render
		// the original output and rewrite the trailing comments.
		res, err := RenderScenarioDetailed(withoutStructured(sum), darRel, Options{Name: name})
		if err != nil {
			return nil, true, err
		}
		res.YAML = rewriteSkippedComments(res.YAML, sum, skipped, reasons)
		res.Skipped = skipped
		return res, true, nil
	}
	return renderStructuredPrimary(sum, darRel, name, best, skipped, reasons), true, nil
}

func countComplex(ts []Template) int {
	n := 0
	for _, t := range ts {
		if t.HasComplexFields() {
			n++
		}
	}
	return n
}

// withoutStructured returns a shallow copy whose structured info is nil, so
// RenderScenarioDetailed takes the original path.
func withoutStructured(sum *Summary) *Summary {
	c := *sum
	c.structured = nil
	return &c
}

// rewriteSkippedComments replaces the original skipped-template comment and
// the "[has complex fields]" marks with the new skipped set.
func rewriteSkippedComments(y []byte, sum *Summary, skipped []Template, reasons map[string]string) []byte {
	s := string(y)
	start := strings.Index(s, "\n# Skipped templates")
	disc := strings.Index(s, "\n# Discovered templates")
	if start >= 0 {
		end := len(s)
		if disc > start {
			end = disc
		}
		s = s[:start] + s[end:]
		disc = strings.Index(s, "\n# Discovered templates")
	}
	stillSkipped := map[string]bool{}
	for _, t := range skipped {
		stillSkipped[t.QualifiedName()] = true
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if strings.HasSuffix(l, " [has complex fields]") {
			q := strings.TrimPrefix(l, "#   - ")
			q = strings.TrimSuffix(q, " [has complex fields]")
			if j := strings.Index(q, " (choices: "); j >= 0 {
				q = q[:j]
			}
			if !stillSkipped[q] {
				lines[i] = strings.TrimSuffix(l, " [has complex fields]")
			}
		}
	}
	s = strings.Join(lines, "\n")
	if len(skipped) > 0 {
		block := "\n# Skipped templates (fields cdx init cannot fill with a starter value):\n"
		for _, t := range skipped {
			block += "#   - " + t.QualifiedName() + " (cannot fill: " + reasons[t.QualifiedName()] + ")\n"
		}
		if disc >= 0 {
			s = s[:disc] + block + s[disc:]
		} else {
			s += block
		}
	}
	_ = sum
	return []byte(s)
}

// renderStructuredPrimary writes a scenario whose primary template has
// structured fields, with earlier create steps for ContractId dependencies.
func renderStructuredPrimary(sum *Summary, darRel, name string, best *templatePlan, skipped []Template, reasons map[string]string) *RenderResult {
	primary := best.tmpl
	parties := append([]string{}, best.parties...)
	outsider := "Outsider"
	for _, p := range parties {
		if p == outsider {
			outsider = "Bystander"
		}
	}
	ids := contractStepIDs(sum)
	plans := map[string]*templatePlan{}
	for _, k := range best.deps {
		for _, t := range sum.Templates {
			if t.QualifiedName() == k {
				p, _ := planTemplate(sum, t)
				plans[k] = p
			}
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Starter privacy scenario generated by cdx init from %s\n", darRel)
	fmt.Fprintf(&b, "# Package: %s", sum.PackageName)
	if sum.PackageVersion != "" {
		fmt.Fprintf(&b, " (%s)", sum.PackageVersion)
	}
	b.WriteString("\n# Customize party names, field values, and steps, then run: cdx test <this-file>\n")
	b.WriteString("# Record, enum, and variant fields are filled with starter values; review them,\n")
	b.WriteString("# including enum constructors and variant tags, before relying on the scenario.\n")
	if len(best.deps) > 0 {
		b.WriteString("# ContractId fields refer to contracts created by earlier steps in this scenario.\n")
	}
	if len(sum.Interfaces) > 0 {
		fmt.Fprintf(&b, "# NOTE: this DAR defines interface(s) (%s). An exercise step cannot name an\n", strings.Join(sum.Interfaces, ", "))
		b.WriteString("# interface choice directly; use a template choice instead.\n")
	}
	b.WriteString("\n")
	b.WriteString("version: 1\n")
	fmt.Fprintf(&b, "name: %s\n", name)
	b.WriteString("dars:\n")
	fmt.Fprintf(&b, "  - %q\n", darRel)
	b.WriteString("parties:\n")
	for _, p := range parties {
		fmt.Fprintf(&b, "  - %s\n", p)
	}
	fmt.Fprintf(&b, "  - %s\n", outsider)
	b.WriteString("steps:\n")

	writeCreate := func(t Template, args string, stepParties []string) {
		fmt.Fprintf(&b, "  - id: %s\n", ids[t.QualifiedName()])
		b.WriteString("    actAs:\n")
		for _, ap := range stepParties {
			fmt.Fprintf(&b, "      - %s\n", ap)
		}
		b.WriteString("    create:\n")
		fmt.Fprintf(&b, "      template: %q\n", t.CreateTemplateRef(sum.PackageName))
		if args == "" {
			b.WriteString("      args: {}\n")
		} else {
			b.WriteString(args)
		}
		b.WriteString("    expect:\n")
		b.WriteString("      visible:\n")
		fmt.Fprintf(&b, "        %s: [%q]\n", stepParties[0], t.QualifiedName())
		b.WriteString("      not_visible:\n")
		fmt.Fprintf(&b, "        %s: [%q]\n", outsider, t.QualifiedName())
	}
	for _, k := range best.deps {
		p := plans[k]
		if p == nil {
			continue
		}
		args := p.args
		if !p.structured {
			args = oldArgs(p.tmpl)
		}
		writeCreate(p.tmpl, args, p.parties)
	}
	writeCreate(primary, best.args, best.parties)
	b.WriteString("invariants:\n")
	fmt.Fprintf(&b, "  - never:\n      party: %s\n      sees: %q\n", outsider, primary.QualifiedName())

	if len(skipped) > 0 {
		b.WriteString("\n# Skipped templates (fields cdx init cannot fill with a starter value):\n")
		for _, t := range skipped {
			fmt.Fprintf(&b, "#   - %s (cannot fill: %s)\n", t.QualifiedName(), reasons[t.QualifiedName()])
		}
	}
	if len(sum.Templates) > 1 || len(primary.Choices) > 0 {
		b.WriteString("\n# Discovered templates and choices in this DAR:\n")
		skip := map[string]bool{}
		for _, t := range skipped {
			skip[t.QualifiedName()] = true
		}
		for _, t := range sum.Templates {
			note := ""
			if skip[t.QualifiedName()] {
				note = " [has complex fields]"
			}
			if len(t.Choices) > 0 {
				fmt.Fprintf(&b, "#   - %s (choices: %s)%s\n", t.QualifiedName(), strings.Join(t.Choices, ", "), note)
			} else {
				fmt.Fprintf(&b, "#   - %s%s\n", t.QualifiedName(), note)
			}
		}
	}
	return &RenderResult{YAML: []byte(b.String()), Primary: primary, Interfaces: sum.Interfaces, Skipped: skipped}
}

// oldArgs renders args for a dependency template that the original code
// could already scaffold, using the original placeholder values.
func oldArgs(t Template) string {
	if len(t.Fields) == 0 {
		return "      args: {}\n"
	}
	_, fieldParty := deriveParties(t)
	var b strings.Builder
	b.WriteString("      args:\n")
	for _, f := range t.Fields {
		fmt.Fprintf(&b, "        %s: %s\n", f.Name, placeholderValue(f, fieldParty))
	}
	return b.String()
}
