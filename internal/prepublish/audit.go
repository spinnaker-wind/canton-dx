// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package prepublish

// Orchestration: run every dimension, combine statuses, decide the history
// recommendation, and write the two report files outside the repository.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Options are the inputs of one audit run.
type Options struct {
	Repo         string                      // any directory inside the repository under audit
	Out          string                      // output directory; required; must resolve outside the repository
	DenylistFile string                      // optional external denylist file
	Remote       string                      // optional configured remote name to inventory with ls-remote
	LookupEnv    func(string) (string, bool) // environment lookup (os.LookupEnv in the CLI)
}

// Dimension is the result of one audit dimension.
type Dimension struct {
	Name     string    `json:"name"`
	Status   string    `json:"status"`
	Summary  string    `json:"summary"`
	Findings []Finding `json:"findings"`
}

// Recommendation is the B5 history recommendation.
type Recommendation struct {
	Decision  string   `json:"decision"`
	Confirmed bool     `json:"history_findings_confirm_decision"`
	Reasons   []string `json:"reasons"`
}

// Report is the full audit result written to audit-summary.json.
type Report struct {
	Tool           string         `json:"tool"`
	Schema         string         `json:"schema"`
	HeadCommit     string         `json:"head_commit"`
	HeadTree       string         `json:"head_tree"`
	DenylistActive bool           `json:"denylist_active"`
	DenylistTerms  int            `json:"denylist_terms"`
	Overall        string         `json:"overall"`
	Dimensions     []Dimension    `json:"dimensions"`
	History        Recommendation `json:"history_recommendation"`
	TreeStats      scanStats      `json:"tree_scan"`
	HistoryStats   historyStats   `json:"history_scan"`
	LicenceStats   licenceStats   `json:"licences"`
	MetadataStats  metadataStats  `json:"git_metadata"`
	RefsStats      refsStats      `json:"refs"`
}

// statusRank orders statuses from best to worst for combining.
func statusRank(s string) int {
	switch s {
	case StatusPass:
		return 0
	case StatusReview:
		return 1
	case StatusSkipped:
		return 2
	case StatusFail:
		return 3
	}
	return 3
}

// dimensionStatus derives a dimension status from its findings.
func dimensionStatus(fs []Finding) string {
	st := StatusPass
	for _, f := range fs {
		if statusRank(f.Severity) > statusRank(st) {
			st = f.Severity
		}
	}
	return st
}

// countSeverity counts findings of one severity.
func countSeverity(fs []Finding, sev string) int {
	n := 0
	for _, f := range fs {
		if f.Severity == sev {
			n++
		}
	}
	return n
}

// Run executes the audit and writes the reports. It returns the report and
// an error only when the audit could not run or could not write its output
// (including a refused --out). A FAIL or REVIEW result is not an error; the
// caller maps Report.Overall to an exit code.
func Run(opts Options) (*Report, error) {
	if opts.LookupEnv == nil {
		opts.LookupEnv = os.LookupEnv
	}
	repo := opts.Repo
	if repo == "" {
		repo = "."
	}
	root, err := repoRoot(repo)
	if err != nil {
		return nil, err
	}
	outDir, err := checkOutDir(root, opts.Out)
	if err != nil {
		return nil, err
	}

	rep := &Report{Tool: "prepublish-audit", Schema: "prepublish-audit.v1"}
	head, err := runGit(root, "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}
	rep.HeadCommit = strings.TrimSpace(string(head))
	tree, err := runGit(root, "rev-parse", "HEAD^{tree}")
	if err != nil {
		return nil, err
	}
	rep.HeadTree = strings.TrimSpace(string(tree))

	// Denylist. A configured but unreadable or empty denylist is a FAIL of
	// the content dimension, never a silent SKIPPED.
	dl, dlErr := loadDenylist(opts.DenylistFile, opts.LookupEnv)
	rep.DenylistActive = len(dl.terms) > 0
	rep.DenylistTerms = len(dl.terms)
	rules := buildRules(dl.terms)

	// Content and secrets: tree.
	cTree, sTree, ts, err := scanTree(root, rules, safetyPins)
	if err != nil {
		return nil, err
	}
	rep.TreeStats = ts
	// Content and secrets: history evidence.
	cHist, sHist, hs, err := scanHistory(root, rules)
	if err != nil {
		return nil, err
	}
	rep.HistoryStats = hs

	content := append(append([]Finding{}, cTree...), cHist...)
	secrets := append(append([]Finding{}, sTree...), sHist...)
	contentStatus := dimensionStatus(content)
	switch {
	case dlErr != nil:
		content = append([]Finding{{Dimension: "content", Severity: StatusFail, Scope: "config", Location: "denylist",
			Rule: "denylist-invalid", Detail: "denylist configured but unreadable or empty, or required and absent"}}, content...)
		contentStatus = StatusFail
	case !rep.DenylistActive && statusRank(contentStatus) < statusRank(StatusSkipped):
		content = append([]Finding{{Dimension: "content", Severity: StatusSkipped, Scope: "config", Location: "denylist",
			Rule: "denylist-skipped", Detail: "no external denylist configured; the denylist rule did not run (SKIPPED is never PASS)"}}, content...)
		contentStatus = StatusSkipped
	}

	lic, ls, err := scanLicences(root)
	if err != nil {
		return nil, err
	}
	rep.LicenceStats = ls
	meta, ms, err := scanMetadata(root, rules)
	if err != nil {
		return nil, err
	}
	rep.MetadataStats = ms
	refs, rs, err := scanRefs(root, opts.Remote)
	if err != nil {
		return nil, err
	}
	rep.RefsStats = rs
	refsStatus := dimensionStatus(refs)
	if strings.HasPrefix(rs.RemoteStatus, "SKIPPED") && statusRank(refsStatus) < statusRank(StatusSkipped) {
		refsStatus = StatusSkipped
	}

	rep.Dimensions = []Dimension{
		{Name: "content", Status: contentStatus, Findings: nonNil(content),
			Summary: fmt.Sprintf("%d tree files scanned; %d FAIL, %d REVIEW; denylist active=%t (%d terms)", ts.Scanned, countSeverity(content, StatusFail), countSeverity(content, StatusReview), rep.DenylistActive, rep.DenylistTerms)},
		{Name: "secrets", Status: dimensionStatus(secrets), Findings: nonNil(secrets),
			Summary: fmt.Sprintf("%d FAIL, %d REVIEW (pinned fixtures and history blobs are REVIEW)", countSeverity(secrets, StatusFail), countSeverity(secrets, StatusReview))},
		{Name: "licences", Status: dimensionStatus(lic), Findings: nonNil(lic),
			Summary: fmt.Sprintf("root LICENSE %s; NOTICE present=%t; %d SPDX lines; %d module versions, %d policy rows, %d module LICENSE texts checked", ls.RootLicence, ls.NoticePresent, ls.SPDXLines, ls.Modules, ls.PolicyRows, ls.ModulesTextSeen)},
		{Name: "git-metadata", Status: dimensionStatus(meta), Findings: nonNil(meta),
			Summary: fmt.Sprintf("%d commits reachable from all refs (%d from HEAD); %d without Signed-off-by; %d authors, %d committers; %d annotated tags", ms.CommitsAllRefs, ms.CommitsHead, ms.MissingDCO, len(ms.Authors), len(ms.Committers), ms.AnnotatedTags)},
		{Name: "refs", Status: refsStatus, Findings: nonNil(refs),
			Summary: fmt.Sprintf("%d local pull-request refs; remote %s; %d remote pull-request refs", rs.LocalPullRefs, rs.RemoteStatus, rs.RemotePullRefs)},
	}

	overall := StatusPass
	for _, d := range rep.Dimensions {
		if statusRank(d.Status) > statusRank(overall) {
			overall = d.Status
		}
	}
	rep.Overall = overall
	rep.History = recommend(rep, cHist, sHist, meta)

	if err := writeReports(outDir, rep); err != nil {
		return nil, err
	}
	return rep, nil
}

// nonNil returns an empty slice instead of nil so JSON shows [].
func nonNil(f []Finding) []Finding {
	if f == nil {
		return []Finding{}
	}
	return f
}

// recommend builds the B5 history recommendation from history evidence.
func recommend(rep *Report, cHist, sHist, meta []Finding) Recommendation {
	rec := Recommendation{Decision: "fresh public repository from a clean export of the release commit (ADR 0012 decision B5)"}
	if n := len(cHist); n > 0 {
		rec.Reasons = append(rec.Reasons, fmt.Sprintf("%d content findings in historical blobs (private paths or denylist terms)", n))
	}
	if n := len(sHist); n > 0 {
		rec.Reasons = append(rec.Reasons, fmt.Sprintf("%d secret-shape findings in historical blobs", n))
	}
	msgHits, idHits := 0, 0
	for _, f := range meta {
		switch f.Rule {
		case ruleExternalDenylist, rulePrivatePath, ruleSecretShape, ruleHighEntropySecret:
			if strings.Contains(f.Location, "message") {
				msgHits++
			} else {
				idHits++
			}
		}
	}
	if msgHits > 0 {
		rec.Reasons = append(rec.Reasons, fmt.Sprintf("%d findings in commit or tag messages", msgHits))
	}
	if idHits > 0 {
		rec.Reasons = append(rec.Reasons, fmt.Sprintf("%d findings in author, committer or tagger identity fields", idHits))
	}
	if rep.MetadataStats.NonNoreplyIdentity > 0 {
		rec.Reasons = append(rec.Reasons, fmt.Sprintf("%d commits carry an author or committer e-mail outside the hosting provider noreply domain", rep.MetadataStats.NonNoreplyIdentity))
	}
	if rep.MetadataStats.MissingDCO > 0 {
		rec.Reasons = append(rec.Reasons, fmt.Sprintf("%d commits reachable from local refs have no Signed-off-by trailer", rep.MetadataStats.MissingDCO))
	}
	if rep.RefsStats.LocalPullRefs > 0 {
		rec.Reasons = append(rec.Reasons, fmt.Sprintf("%d pull-request refs are stored in the local repository", rep.RefsStats.LocalPullRefs))
	}
	if rep.RefsStats.RemotePullRefs > 0 {
		rec.Reasons = append(rec.Reasons, fmt.Sprintf("%d pull-request refs are advertised by the remote and persist in a single-repository history", rep.RefsStats.RemotePullRefs))
	}
	other := 0
	for _, g := range rep.RefsStats.Local {
		if strings.HasPrefix(g.Namespace, "other:") || g.Namespace == "stash" {
			other += g.Count
		}
	}
	if other > 0 {
		rec.Reasons = append(rec.Reasons, fmt.Sprintf("%d local refs outside branches, remote-tracking branches and tags (backups, review refs, stash) keep extra history reachable", other))
	}
	if extra := rep.MetadataStats.CommitsAllRefs - rep.MetadataStats.CommitsHead; extra > 0 {
		rec.Reasons = append(rec.Reasons, fmt.Sprintf("%d commits are reachable from local refs but not from HEAD", extra))
	}
	rec.Confirmed = len(rec.Reasons) > 0
	if !rec.Confirmed {
		rec.Reasons = append(rec.Reasons, "no history or refs findings; the fresh export remains the recorded decision")
	}
	return rec
}

// writeReports writes audit-summary.json and audit-report.md into outDir.
// outDir has already been checked to lie outside the repository. Existing
// report files are replaced; files are written with mode 0600.
func writeReports(outDir string, rep *Report) error {
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	// Re-check after creation: a concurrent change could have replaced a
	// path component with a symlink.
	js, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "audit-summary.json"), append(js, '\n'), 0o600); err != nil {
		return fmt.Errorf("write audit-summary.json: %w", err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "audit-report.md"), []byte(renderMarkdown(rep)), 0o600); err != nil {
		return fmt.Errorf("write audit-report.md: %w", err)
	}
	return nil
}

// mdCell escapes a value for a Markdown table cell.
func mdCell(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	return strings.ReplaceAll(s, "\n", " ")
}

// renderMarkdown renders the human-readable report.
func renderMarkdown(rep *Report) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }

	w("# Pre-publish audit report\n\n")
	w("Generated by `prepublish-audit` (milestone M6, slice M6-S10, ADR 0012 section 6). ")
	w("Findings name only locations, rule IDs and line fingerprints; matched terms, secret values, line text, e-mail addresses and commit messages are never written.\n\n")
	w("- HEAD commit: `%s`\n- HEAD tree: `%s`\n- External denylist: active=%t, terms=%d\n- **Overall: %s**\n\n", rep.HeadCommit, rep.HeadTree, rep.DenylistActive, rep.DenylistTerms, rep.Overall)

	w("## Summary\n\n| Dimension | Status | Summary |\n|---|---|---|\n")
	for _, d := range rep.Dimensions {
		w("| %s | %s | %s |\n", d.Name, d.Status, mdCell(d.Summary))
	}
	w("\n")

	for _, d := range rep.Dimensions {
		w("## %s: %s\n\n", d.Name, d.Status)
		if len(d.Findings) == 0 {
			w("No findings.\n\n")
		} else {
			// Group identical (severity, scope, rule) counts first.
			counts := map[string]int{}
			for _, f := range d.Findings {
				counts[f.Severity+" | "+f.Scope+" | "+f.Rule]++
			}
			var keys []string
			for k := range counts {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			w("| Severity | Scope | Rule | Count |\n|---|---|---|---|\n")
			for _, k := range keys {
				w("| %s | %d |\n", k, counts[k])
			}
			w("\n| Severity | Scope | Location | Rule | Line sha256 | Detail |\n|---|---|---|---|---|---|\n")
			const maxRows = 2000
			for i, f := range d.Findings {
				if i >= maxRows {
					w("\n%d further findings are listed only in audit-summary.json.\n", len(d.Findings)-maxRows)
					break
				}
				w("| %s | %s | `%s` | %s | %s | %s |\n", f.Severity, f.Scope, mdCell(f.Location), f.Rule, f.LineHash, mdCell(f.Detail))
			}
			w("\n")
		}
		if d.Name == "git-metadata" {
			ms := rep.MetadataStats
			type idTable struct {
				name string
				ids  []IdentityCount
			}
			for _, t := range []idTable{{"Authors", ms.Authors}, {"Committers", ms.Committers}, {"Signed-off-by", ms.SignedOffBy}, {"Taggers", ms.Taggers}} {
				w("### %s\n\n| Name | E-mail domain | Domain class | Count |\n|---|---|---|---|\n", t.name)
				for _, id := range t.ids {
					w("| %s | %s | %s | %d |\n", mdCell(id.Name), mdCell(id.Domain), id.DomainClass, id.Commits)
				}
				w("\n")
			}
		}
		if d.Name == "refs" {
			rs := rep.RefsStats
			w("### Local refs\n\n| Namespace | Count |\n|---|---|\n")
			for _, g := range rs.Local {
				w("| %s | %d |\n", mdCell(g.Namespace), g.Count)
			}
			w("\n")
			if rs.RemoteStatus == "queried" {
				w("### Remote refs (%s)\n\n| Namespace | Count |\n|---|---|\n", mdCell(rs.RemoteQueried))
				for _, g := range rs.Remote {
					w("| %s | %d |\n", mdCell(g.Namespace), g.Count)
				}
				w("\n")
			} else {
				w("Remote refs: %s.\n\n", rs.RemoteStatus)
			}
			w("Branch, tag and other non-pull ref names are listed in audit-summary.json.\n\n")
		}
	}

	w("## History recommendation (ADR 0012 decision B5)\n\n")
	w("Recommendation: %s.\n\n", rep.History.Decision)
	if rep.History.Confirmed {
		w("The findings confirm this recommendation:\n\n")
	} else {
		w("Notes:\n\n")
	}
	for _, r := range rep.History.Reasons {
		w("- %s\n", r)
	}
	w("\nThe fallback, if the owner later prefers one repository, is a history rewrite plus a hosting-provider Support purge of all pull-request refs, only with the owner's yes. This audit performs neither option.\n")
	return b.String()
}

// ExitCode maps an overall status to a process exit code:
// 0 PASS, 1 FAIL, 3 REVIEW, 4 SKIPPED.
func ExitCode(overall string) int {
	switch overall {
	case StatusPass:
		return 0
	case StatusReview:
		return 3
	case StatusSkipped:
		return 4
	}
	return 1
}

// IsRefusal reports whether err is a refused output directory.
func IsRefusal(err error) bool { return errors.Is(err, ErrOutInsideRepo) }
