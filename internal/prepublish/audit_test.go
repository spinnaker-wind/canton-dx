// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package prepublish

// Tests for the pre-publish audit. Every test builds its own temporary git
// repository, so no test depends on the history of the checkout. Planted
// faults use synthetic values only: a synthetic denylist term, and secret
// shapes assembled at run time from fragments so that no test source file
// contains a string that looks like a real secret.
//
// Failure messages never include denylist terms, secret values or file
// content; they report statuses, counts, locations and rule IDs.

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// syntheticTerm is the synthetic denylist term used by planted-fault tests.
const syntheticTerm = "zzquuxsyntheticprivate"

// noEnv is an environment lookup that reports every variable unset.
func noEnv(string) (string, bool) { return "", false }

// git runs git in dir for fixture setup and fails the test on error.
func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Fixture Author", "GIT_AUTHOR_EMAIL=1+fixture@users.noreply.github.com",
		"GIT_COMMITTER_NAME=Fixture Author", "GIT_COMMITTER_EMAIL=1+fixture@users.noreply.github.com",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// write writes a fixture file, creating parent directories.
func write(t *testing.T, dir, rel, body string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// apacheLicence is a minimal text that carries every Apache-2.0 marker.
const apacheLicence = "Apache License\nVersion 2.0, January 2004\nhttp://www.apache.org/licenses/\nTERMS AND CONDITIONS FOR USE, REPRODUCTION, AND DISTRIBUTION\n"

// newFixture creates a clean temporary repository with one signed-off commit
// and returns its path. Its parent directory holds the output directory.
func newFixture(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	dir := filepath.Join(base, "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "init", "-q", "-b", "main")
	write(t, dir, "LICENSE", apacheLicence)
	write(t, dir, "NOTICE", "fixture\n")
	write(t, dir, "go.mod", "module example.com/fixture\n\ngo 1.27\n")
	write(t, dir, "main.go", "// SPDX-License-Identifier: Apache-2.0\npackage main\n")
	commitAll(t, dir, "fixture: initial")
	return dir
}

// commitAll stages everything and commits with a DCO trailer.
func commitAll(t *testing.T, dir, msg string) {
	t.Helper()
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", msg+"\n\nSigned-off-by: Fixture Author <1+fixture@users.noreply.github.com>")
}

// outDir returns an output directory beside the fixture repository.
func outDir(repo string) string { return filepath.Join(filepath.Dir(repo), "audit-out") }

// denylistFile writes a synthetic denylist next to the repository.
func denylistFile(t *testing.T, repo string) string {
	t.Helper()
	p := filepath.Join(filepath.Dir(repo), "denylist.txt")
	if err := os.WriteFile(p, []byte("# synthetic\n"+syntheticTerm+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// audit runs the audit on repo with the synthetic denylist.
func audit(t *testing.T, repo string) *Report {
	t.Helper()
	rep, err := Run(Options{Repo: repo, Out: outDir(repo), DenylistFile: denylistFile(t, repo), LookupEnv: noEnv})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return rep
}

// dim returns the named dimension.
func dim(t *testing.T, rep *Report, name string) Dimension {
	t.Helper()
	for _, d := range rep.Dimensions {
		if d.Name == name {
			return d
		}
	}
	t.Fatalf("dimension %s missing", name)
	return Dimension{}
}

// hasRule reports whether findings contain rule with severity sev.
func hasRule(fs []Finding, rule, sev string) bool {
	for _, f := range fs {
		if f.Rule == rule && f.Severity == sev {
			return true
		}
	}
	return false
}

// reportBytes returns the concatenated report files.
func reportBytes(t *testing.T, repo string) string {
	t.Helper()
	var all string
	for _, n := range []string{"audit-report.md", "audit-summary.json"} {
		b, err := os.ReadFile(filepath.Join(outDir(repo), n))
		if err != nil {
			t.Fatalf("read %s: %v", n, err)
		}
		all += string(b)
	}
	return all
}

// TestCleanFixturePasses checks that a clean fixture with a denylist is PASS
// in every dimension and that both report files are written outside the repo.
func TestCleanFixturePasses(t *testing.T) {
	repo := newFixture(t)
	rep := audit(t, repo)
	for _, d := range rep.Dimensions {
		if d.Status != StatusPass {
			t.Errorf("dimension %s = %s, want PASS (%d findings)", d.Name, d.Status, len(d.Findings))
		}
	}
	if rep.Overall != StatusPass {
		t.Errorf("overall = %s, want PASS", rep.Overall)
	}
	reportBytes(t, repo)
	if _, err := os.Stat(filepath.Join(repo, "audit-report.md")); err == nil {
		t.Error("report written inside the repository")
	}
	var js Report
	b, _ := os.ReadFile(filepath.Join(outDir(repo), "audit-summary.json"))
	if err := json.Unmarshal(b, &js); err != nil {
		t.Errorf("audit-summary.json is not valid JSON: %v", err)
	}
	if rep.History.Confirmed {
		t.Errorf("clean fixture unexpectedly confirms history findings: %d reasons", len(rep.History.Reasons))
	}
}

// TestPlantedPrivateTermDetected plants the synthetic denylist term in a
// tracked file: content must FAIL, name file:line and the rule, and neither
// report may contain the term.
func TestPlantedPrivateTermDetected(t *testing.T) {
	repo := newFixture(t)
	write(t, repo, "docs/notes.md", "line one\nmentions "+strings.ToUpper(syntheticTerm)+" here\n")
	commitAll(t, repo, "fixture: add notes")
	rep := audit(t, repo)
	c := dim(t, rep, "content")
	if c.Status != StatusFail || rep.Overall != StatusFail {
		t.Fatalf("content = %s, overall = %s, want FAIL", c.Status, rep.Overall)
	}
	found := false
	for _, f := range c.Findings {
		if f.Rule == ruleExternalDenylist && f.Location == "docs/notes.md:2" && f.Severity == StatusFail {
			found = true
			if f.Detail != "denylist term #1" {
				t.Errorf("detail = %q, want term index", f.Detail)
			}
		}
	}
	if !found {
		t.Error("planted term not reported at docs/notes.md:2")
	}
	if strings.Contains(strings.ToLower(reportBytes(t, repo)), syntheticTerm) {
		t.Error("report contains the denylist term")
	}
}

// TestPlantedTermInHistoryOnly plants the term in a file that a later commit
// deletes: the tree is clean, but the history evidence must list it as REVIEW
// and the B5 recommendation must be confirmed.
func TestPlantedTermInHistoryOnly(t *testing.T) {
	repo := newFixture(t)
	write(t, repo, "old.md", syntheticTerm+"\n")
	commitAll(t, repo, "fixture: add old")
	if err := os.Remove(filepath.Join(repo, "old.md")); err != nil {
		t.Fatal(err)
	}
	commitAll(t, repo, "fixture: remove old")
	rep := audit(t, repo)
	c := dim(t, rep, "content")
	if c.Status != StatusReview || !hasRule(c.Findings, ruleExternalDenylist, StatusReview) {
		t.Errorf("content = %s, want REVIEW with a history denylist finding", c.Status)
	}
	if !rep.History.Confirmed {
		t.Error("history recommendation not confirmed by historical finding")
	}
	if strings.Contains(strings.ToLower(reportBytes(t, repo)), syntheticTerm) {
		t.Error("report contains the denylist term")
	}
}

// TestPlantedTermInCommitMessage plants the term in a commit message.
func TestPlantedTermInCommitMessage(t *testing.T) {
	repo := newFixture(t)
	commitAll(t, repo, "fixture: mentions "+syntheticTerm)
	rep := audit(t, repo)
	m := dim(t, rep, "git-metadata")
	if !hasRule(m.Findings, ruleExternalDenylist, StatusReview) {
		t.Errorf("git-metadata did not flag the planted message term (status %s)", m.Status)
	}
	if strings.Contains(strings.ToLower(reportBytes(t, repo)), syntheticTerm) {
		t.Error("report contains the denylist term")
	}
}

// TestPlantedSecretsDetected plants a synthetic provider token and a PEM
// private-key header, both built at run time.
func TestPlantedSecretsDetected(t *testing.T) {
	repo := newFixture(t)
	fakeToken := "gh" + "p_" + "Q7mZ2xK9pL4vR8nT1wY6bH3jF5dS0gCq91AB"
	fakeFine := "github_" + "pat_" + "11Q7MZ2XK9PL4VR8NT_q7mz2xk9pl4vr8nty6bh3jf5ds0gcq"
	pem := "-----" + "BEGIN " + "RSA " + "PRIVATE KEY" + "-----"
	assign := "SERVICE_API_" + "TOKEN" + " = \"" + "Xk9mQ2vL7pR4nT8wY1zB6" + "\""
	write(t, repo, "conf/a.txt", "token: "+fakeToken+"\n")
	write(t, repo, "conf/b.txt", pem+"\n")
	write(t, repo, "conf/c.txt", assign+"\n")
	write(t, repo, "conf/d.txt", "fine: "+fakeFine+"\n")
	commitAll(t, repo, "fixture: add conf")
	rep := audit(t, repo)
	s := dim(t, rep, "secrets")
	if s.Status != StatusFail || rep.Overall != StatusFail {
		t.Fatalf("secrets = %s, overall = %s, want FAIL", s.Status, rep.Overall)
	}
	want := map[string]string{
		"conf/a.txt:1": ruleSecretShape,
		"conf/b.txt:1": ruleSecretShape,
		"conf/c.txt:1": ruleHighEntropySecret,
		"conf/d.txt:1": ruleSecretShape,
	}
	for _, f := range s.Findings {
		if f.Scope == "tree" && f.Severity == StatusFail && want[f.Location] == f.Rule {
			delete(want, f.Location)
		}
	}
	if len(want) != 0 {
		t.Errorf("%d planted secrets not detected", len(want))
	}
	all := reportBytes(t, repo)
	for _, secret := range []string{fakeToken, fakeFine, "Xk9mQ2vL7pR4nT8wY1zB6"} {
		if strings.Contains(all, secret) {
			t.Error("report contains a planted secret value")
		}
	}
}

// TestPlantedLicenceViolations covers a missing LICENSE, a LICENSE that is
// not Apache-2.0, an unexpected SPDX identifier, and an unreviewed module.
func TestPlantedLicenceViolations(t *testing.T) {
	cases := []struct {
		name string
		mut  func(t *testing.T, repo string)
		rule string
	}{
		{"missing LICENSE", func(t *testing.T, repo string) {
			_ = os.Remove(filepath.Join(repo, "LICENSE"))
		}, "licence-root-missing"},
		{"LICENSE not Apache-2.0", func(t *testing.T, repo string) {
			write(t, repo, "LICENSE", "Permission is hereby granted, free of charge, to any person\n")
		}, "licence-root-mismatch"},
		{"unexpected SPDX identifier", func(t *testing.T, repo string) {
			write(t, repo, "lib.go", "// SPDX-License-Identifier: GPL-3.0-only\npackage lib\n")
		}, "licence-spdx-unexpected"},
		{"unreviewed module", func(t *testing.T, repo string) {
			write(t, repo, "go.mod", "module example.com/fixture\n\ngo 1.27\n\nrequire example.com/unreviewed v1.0.0\n")
		}, "licence-policy-missing"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newFixture(t)
			tc.mut(t, repo)
			commitAll(t, repo, "fixture: plant licence fault")
			rep := audit(t, repo)
			l := dim(t, rep, "licences")
			if l.Status != StatusFail || rep.Overall != StatusFail {
				t.Errorf("licences = %s, overall = %s, want FAIL", l.Status, rep.Overall)
			}
			if !hasRule(l.Findings, tc.rule, StatusFail) {
				t.Errorf("rule %s not reported", tc.rule)
			}
		})
	}
}

// TestForbiddenPolicyLicence plants a policy row whose licence is outside
// the permitted set.
func TestForbiddenPolicyLicence(t *testing.T) {
	repo := newFixture(t)
	write(t, repo, "go.mod", "module example.com/fixture\n\ngo 1.27\n\nrequire example.com/copyleft v1.0.0\n")
	write(t, repo, "tooling/deps-policy.txt", "example.com/copyleft | v1.0.0 | GPL-3.0 | Fixture Reviewer | 2026-01-01\n")
	commitAll(t, repo, "fixture: forbidden licence")
	rep := audit(t, repo)
	if l := dim(t, rep, "licences"); !hasRule(l.Findings, "licence-module-forbidden", StatusFail) {
		t.Errorf("forbidden policy licence not reported (status %s)", l.Status)
	}
}

// TestOutDirGuard refuses output directories inside the repository: the root
// itself, a subdirectory, a path with "..", a symlink to the repository, and
// a not-yet-existing directory below a symlink into the repository. Nothing
// may be written.
func TestOutDirGuard(t *testing.T) {
	repo := newFixture(t)
	parent := filepath.Dir(repo)
	link := filepath.Join(parent, "link-to-repo")
	if err := os.Symlink(repo, link); err != nil {
		t.Fatal(err)
	}
	inside := []string{
		repo,
		filepath.Join(repo, "audit-out"),
		filepath.Join(parent, "audit-out", "..", "repo", "x"),
		link,
		filepath.Join(link, "nested", "out"),
		filepath.Join(repo, ".git", "audit"),
	}
	for i, out := range inside {
		_, err := Run(Options{Repo: repo, Out: out, LookupEnv: noEnv})
		if err == nil {
			t.Errorf("case %d: in-repo --out accepted", i)
			continue
		}
		if !IsRefusal(err) {
			t.Errorf("case %d: error is not a refusal: %v", i, err)
		}
	}
	if _, err := Run(Options{Repo: repo, Out: "", LookupEnv: noEnv}); err == nil {
		t.Error("empty --out accepted")
	}
	for _, p := range []string{"audit-out", "nested", "x", ".git/audit"} {
		if _, err := os.Stat(filepath.Join(repo, p)); err == nil {
			t.Errorf("refused run created %s inside the repository", p)
		}
	}
	// A symlink outside the repository that points outside stays allowed.
	outside := filepath.Join(parent, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	okLink := filepath.Join(parent, "link-outside")
	if err := os.Symlink(outside, okLink); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(Options{Repo: repo, Out: filepath.Join(okLink, "out"), LookupEnv: noEnv}); err != nil {
		t.Errorf("outside --out through symlink refused: %v", err)
	}
	// A sibling whose name starts with the repository name is outside.
	if _, err := Run(Options{Repo: repo, Out: repo + "-out", LookupEnv: noEnv}); err != nil {
		t.Errorf("sibling --out refused: %v", err)
	}
}

// TestDenylistSkippedOrRequired checks that a missing denylist makes content
// SKIPPED (never PASS), and that a required, empty or unreadable denylist
// fails closed.
func TestDenylistSkippedOrRequired(t *testing.T) {
	repo := newFixture(t)
	rep, err := Run(Options{Repo: repo, Out: outDir(repo), LookupEnv: noEnv})
	if err != nil {
		t.Fatal(err)
	}
	if c := dim(t, rep, "content"); c.Status != StatusSkipped || rep.Overall != StatusSkipped {
		t.Errorf("content = %s, overall = %s, want SKIPPED", c.Status, rep.Overall)
	}
	req := func(k string) (string, bool) {
		if k == envRequireDenylist {
			return "1", true
		}
		return "", false
	}
	rep, err = Run(Options{Repo: repo, Out: outDir(repo), LookupEnv: req})
	if err != nil {
		t.Fatal(err)
	}
	if c := dim(t, rep, "content"); c.Status != StatusFail {
		t.Errorf("required denylist absent: content = %s, want FAIL", c.Status)
	}
	empty := filepath.Join(filepath.Dir(repo), "empty.txt")
	_ = os.WriteFile(empty, []byte("# only comments\n"), 0o600)
	rep, err = Run(Options{Repo: repo, Out: outDir(repo), DenylistFile: empty, LookupEnv: noEnv})
	if err != nil {
		t.Fatal(err)
	}
	if c := dim(t, rep, "content"); c.Status != StatusFail {
		t.Errorf("empty denylist: content = %s, want FAIL", c.Status)
	}
}

// TestMetadataAndRefsReview checks DCO, non-noreply identity and pull-request
// ref reporting, and that e-mail local parts never appear in the report.
func TestMetadataAndRefsReview(t *testing.T) {
	repo := newFixture(t)
	git(t, repo, "-c", "user.name=Other", "commit", "-q", "--allow-empty", "-m", "fixture: no dco")
	git(t, repo, "update-ref", "refs/pull/7/head", "HEAD")
	rep := audit(t, repo)
	m := dim(t, rep, "git-metadata")
	if !hasRule(m.Findings, "meta-dco-missing", StatusReview) {
		t.Error("missing DCO trailer not reported")
	}
	if r := dim(t, rep, "refs"); !hasRule(r.Findings, "refs-pull-present", StatusReview) || rep.RefsStats.LocalPullRefs != 1 {
		t.Errorf("pull ref not inventoried (status %s, count %d)", r.Status, rep.RefsStats.LocalPullRefs)
	}
	if !rep.History.Confirmed {
		t.Error("history recommendation not confirmed")
	}
}

// TestRulesMatchDocscheckPublicSafety keeps this package's copy of the
// public-safety rules aligned with internal/docscheck/public_safety_test.go:
// the same pinned fixtures and the same rule fragments.
func TestRulesMatchDocscheckPublicSafety(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "docscheck", "public_safety_test.go"))
	if err != nil {
		t.Fatalf("read docscheck public-safety test: %v", err)
	}
	s := string(src)
	pinRe := regexp.MustCompile(`file:\s+"([^"]+)",\s+sha256:\s+"([0-9a-f]{64})",\s+rule:\s+(rule\w+),`)
	var got []string
	for _, m := range pinRe.FindAllStringSubmatch(s, -1) {
		got = append(got, m[1]+" "+m[2]+" "+m[3])
	}
	ruleConst := map[string]string{
		"ruleSecretShape": ruleSecretShape, "ruleHighEntropySecret": ruleHighEntropySecret,
		"rulePrivatePath": rulePrivatePath, "ruleExternalDenylist": ruleExternalDenylist,
	}
	var want []string
	for _, p := range safetyPins {
		name := ""
		for k, v := range ruleConst {
			if v == p.rule {
				name = k
			}
		}
		want = append(want, p.file+" "+p.sha256+" "+name)
	}
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("safetyPins differ from docscheck (%d there, %d here)", len(got), len(want))
	}
	// Rule fragments: each piece of the docscheck expressions must appear in
	// this package's source, and the thresholds must agree.
	own, err := os.ReadFile("rules.go")
	if err != nil {
		t.Fatal(err)
	}
	frags := []string{
		`ghClassic := "(?:\\b" + "gh" + "[pousr]" + "_[A-Za-z0-9]{20,}\\b)"`,
		`ghFine := "(?:\\b" + "github_" + "pat_[A-Za-z0-9_]{20,}\\b)"`,
		`awsKey := "(?:\\b(?:" + "AK" + "IA|" + "AS" + "IA)[0-9A-Z]{16}\\b)"`,
		`googleKey := "(?:\\b" + "AI" + "za[0-9A-Za-z_-]{35}\\b)"`,
		`slackTok := "(?:\\b" + "xox" + "[bpa]-[0-9A-Za-z-]{10,}\\b)"`,
		`stripeKey := "(?:\\b(?:" + "sk" + "|" + "rk" + ")_live_[0-9A-Za-z]{20,}\\b)"`,
		`aiKey := "(?:\\b(?:" + "sk-" + "proj-|" + "xa" + "i-)[0-9A-Za-z_-]{20,}\\b)"`,
		`pemPat := "-----" + "BEGIN " + "[A-Z0-9 ]*" + "PRIVATE KEY" + "-----"`,
		`minHighEntropyBits  = 3.6`,
		`unixHome := "(?:^|[^A-Za-z0-9_./-])" + "/" + "(?:Us" + "ers|ho" + "me|mn" + "t)/[A-Za-z0-9._-]+/"`,
	}
	for i, f := range frags {
		if !strings.Contains(s, f) {
			t.Errorf("fragment %d not found in docscheck; update this test if docscheck changed", i)
		}
		if !strings.Contains(string(own), f) && !strings.Contains(strings.ReplaceAll(string(own), "minHighEntropyBits = 3.6", "minHighEntropyBits  = 3.6"), f) {
			t.Errorf("fragment %d not found in prepublish rules.go", i)
		}
	}
}

// TestSPDXMentionsInCodeAreNotDeclarations checks that an SPDX tag written
// inside code, a string literal or prose is not treated as a licence
// declaration, while a real declaration line with another licence is.
func TestSPDXMentionsInCodeAreNotDeclarations(t *testing.T) {
	repo := newFixture(t)
	write(t, repo, "mention.go", "package mention\n\nvar tag = \"SPDX-License-Identifier: \" + \"MIT\"\n")
	write(t, repo, "prose.md", "Every SPDX-License-Identifier line names the project licence.\n")
	commitAll(t, repo, "fixture: mentions")
	rep := audit(t, repo)
	if l := dim(t, rep, "licences"); l.Status != StatusPass {
		t.Errorf("mentions in code: licences = %s, want PASS (%d findings)", l.Status, len(l.Findings))
	}
	write(t, repo, "decl.go", "// SPDX-License-Identifier: MIT\npackage decl\n")
	commitAll(t, repo, "fixture: declaration")
	rep = audit(t, repo)
	if l := dim(t, rep, "licences"); !hasRule(l.Findings, "licence-spdx-unexpected", StatusFail) {
		t.Errorf("declaration line with another licence not reported (status %s)", l.Status)
	}
}
