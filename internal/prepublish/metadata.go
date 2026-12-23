// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package prepublish

// Git-metadata and refs dimensions.
//
// Git metadata covers every commit reachable from any local ref, plus every
// annotated tag. It reports identities by display name and e-mail domain
// only (never the full e-mail address), counts DCO trailers, and scans each
// commit message, author name, author e-mail, committer name and committer
// e-mail with the same content, secret and denylist rules as the tree.
// Findings name the commit or tag object and the field, never the text.
//
// Refs covers every ref stored in the local repository and, optionally, every
// ref advertised by a named remote (read with "git ls-remote", which does not
// change the repository).

import (
	"fmt"
	"sort"
	"strings"
)

// IdentityCount counts commits for one identity.
//
// DomainClass is one of:
//
//	github-noreply       e-mail domain users.noreply.github.com
//	github-web-ui        e-mail domain github.com (commits made by the hosting web UI)
//	other-domain         any other domain
type IdentityCount struct {
	Name        string `json:"name"`
	Domain      string `json:"email_domain"`
	DomainClass string `json:"domain_class"`
	Commits     int    `json:"commits"`
}

// metadataStats summarises git metadata.
type metadataStats struct {
	CommitsAllRefs     int             `json:"commits_reachable_all_refs"`
	CommitsHead        int             `json:"commits_reachable_from_head"`
	MergeCommits       int             `json:"merge_commits_all_refs"`
	MissingDCO         int             `json:"commits_without_signed_off_by"`
	AnnotatedTags      int             `json:"annotated_tags"`
	Authors            []IdentityCount `json:"authors"`
	Committers         []IdentityCount `json:"committers"`
	Taggers            []IdentityCount `json:"taggers"`
	SignedOffBy        []IdentityCount `json:"signed_off_by"`
	NonNoreplyIdentity int             `json:"commits_with_non_noreply_identity"`
}

// emailDomain returns the lower-case domain part of an e-mail address, or
// "(none)" when there is no '@'.
func emailDomain(email string) string {
	i := strings.LastIndex(email, "@")
	if i < 0 || i == len(email)-1 {
		return "(none)"
	}
	return strings.ToLower(email[i+1:])
}

// domainClass classifies an e-mail domain.
func domainClass(domain string) string {
	switch domain {
	case "users.noreply.github.com":
		return "github-noreply"
	case "github.com":
		return "github-web-ui"
	}
	return "other-domain"
}

// identityCounter accumulates identity counts.
type identityCounter map[string]*IdentityCount

// add counts one occurrence of name <email>.
func (c identityCounter) add(name, email string) {
	d := emailDomain(email)
	k := name + "\x00" + d
	if c[k] == nil {
		c[k] = &IdentityCount{Name: name, Domain: d, DomainClass: domainClass(d)}
	}
	c[k].Commits++
}

// list returns the counts sorted by count (descending), then name.
func (c identityCounter) list() []IdentityCount {
	out := make([]IdentityCount, 0, len(c))
	for _, v := range c {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Commits != out[j].Commits {
			return out[i].Commits > out[j].Commits
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Domain < out[j].Domain
	})
	return out
}

// scanMetaText scans one metadata text (a message or an identity field) and
// appends findings. field names the scanned field.
func scanMetaText(rules compiledRules, object, field, text string) []Finding {
	var fs []Finding
	for idx, line := range strings.Split(text, "\n") {
		for _, hit := range rules.scanLine(line) {
			h := trimmedLineSHA256(line)
			loc := fmt.Sprintf("%s %s", object, field)
			if field == "message" {
				loc = fmt.Sprintf("%s message line %d", object, idx+1)
			}
			f := Finding{Dimension: "git-metadata", Severity: StatusReview, Scope: "metadata", Location: loc, Rule: hit.rule, LineHash: h[:12]}
			if hit.termIdx >= 0 {
				f.Detail = fmt.Sprintf("denylist term #%d", hit.termIdx+1)
			}
			fs = append(fs, f)
		}
	}
	return fs
}

// scanMetadata runs the git-metadata dimension.
func scanMetadata(root string, rules compiledRules) ([]Finding, metadataStats, error) {
	var fs []Finding
	var st metadataStats

	// Record format: fields separated by 0x1f, records by 0x1e.
	const format = "%x1e%H%x1f%an%x1f%ae%x1f%cn%x1f%ce%x1f%P%x1f%(trailers:key=Signed-off-by,valueonly,separator=%x1d)%x1f%B"
	out, err := runGit(root, "log", "--all", "--format="+format)
	if err != nil {
		return nil, st, err
	}
	headOut, err := runGit(root, "rev-list", "HEAD")
	if err != nil {
		return nil, st, err
	}
	st.CommitsHead = len(strings.Fields(string(headOut)))

	authors, committers, sob := identityCounter{}, identityCounter{}, identityCounter{}
	for _, rec := range strings.Split(string(out), "\x1e") {
		if strings.TrimSpace(rec) == "" {
			continue
		}
		f := strings.SplitN(rec, "\x1f", 8)
		if len(f) != 8 {
			return nil, st, fmt.Errorf("unexpected git log record shape (%d fields)", len(f))
		}
		hash, an, ae, cn, ce, parents, trailers, body := f[0], f[1], f[2], f[3], f[4], f[5], f[6], f[7]
		st.CommitsAllRefs++
		if len(strings.Fields(parents)) > 1 {
			st.MergeCommits++
		}
		authors.add(an, ae)
		committers.add(cn, ce)

		hasSOB := false
		for _, t := range strings.Split(trailers, "\x1d") {
			t = strings.TrimSpace(t)
			if t == "" {
				continue
			}
			hasSOB = true
			name, email := t, ""
			if i := strings.LastIndex(t, "<"); i >= 0 {
				name = strings.TrimSpace(t[:i])
				email = strings.TrimSuffix(strings.TrimSpace(t[i+1:]), ">")
			}
			sob.add(name, email)
		}
		if !hasSOB {
			st.MissingDCO++
			fs = append(fs, Finding{Dimension: "git-metadata", Severity: StatusReview, Scope: "metadata",
				Location: "commit:" + hash[:12], Rule: "meta-dco-missing", Detail: "commit has no Signed-off-by trailer"})
		}

		nonNoreply := false
		for _, id := range []struct{ field, name, email string }{{"author", an, ae}, {"committer", cn, ce}} {
			if domainClass(emailDomain(id.email)) != "github-noreply" {
				nonNoreply = true
				fs = append(fs, Finding{Dimension: "git-metadata", Severity: StatusReview, Scope: "metadata",
					Location: "commit:" + hash[:12] + " " + id.field, Rule: "meta-identity-non-noreply",
					Detail: "e-mail domain class " + domainClass(emailDomain(id.email))})
			}
		}
		if nonNoreply {
			st.NonNoreplyIdentity++
		}

		fs = append(fs, scanMetaText(rules, "commit:"+hash[:12], "message", body)...)
		fs = append(fs, scanMetaText(rules, "commit:"+hash[:12], "author-name", an)...)
		fs = append(fs, scanMetaText(rules, "commit:"+hash[:12], "author-email", ae)...)
		fs = append(fs, scanMetaText(rules, "commit:"+hash[:12], "committer-name", cn)...)
		fs = append(fs, scanMetaText(rules, "commit:"+hash[:12], "committer-email", ce)...)
	}

	// Annotated tags: tagger identity and tag message.
	taggers := identityCounter{}
	tags, err := runGit(root, "for-each-ref", "--format=%(objecttype) %(objectname)", "refs/tags")
	if err != nil {
		return nil, st, err
	}
	for _, l := range strings.Split(strings.TrimSpace(string(tags)), "\n") {
		fl := strings.Fields(l)
		if len(fl) != 2 || fl[0] != "tag" {
			continue
		}
		st.AnnotatedTags++
		raw, err := runGit(root, "cat-file", "tag", fl[1])
		if err != nil {
			return nil, st, err
		}
		header, msg, _ := strings.Cut(string(raw), "\n\n")
		for _, hl := range strings.Split(header, "\n") {
			if !strings.HasPrefix(hl, "tagger ") {
				continue
			}
			t := strings.TrimPrefix(hl, "tagger ")
			name, email := t, ""
			if i := strings.Index(t, " <"); i >= 0 {
				name = t[:i]
				rest := t[i+2:]
				if j := strings.Index(rest, ">"); j >= 0 {
					email = rest[:j]
				}
			}
			taggers.add(name, email)
			fs = append(fs, scanMetaText(rules, "tag:"+fl[1][:12], "tagger-name", name)...)
			fs = append(fs, scanMetaText(rules, "tag:"+fl[1][:12], "tagger-email", email)...)
		}
		fs = append(fs, scanMetaText(rules, "tag:"+fl[1][:12], "message", msg)...)
	}

	st.Authors = authors.list()
	st.Committers = committers.list()
	st.SignedOffBy = sob.list()
	st.Taggers = taggers.list()
	return fs, st, nil
}

// RefGroup counts refs in one namespace.
type RefGroup struct {
	Namespace string   `json:"namespace"`
	Count     int      `json:"count"`
	Names     []string `json:"names,omitempty"` // listed for namespaces other than pull refs
}

// refsStats summarises the refs inventory.
type refsStats struct {
	Local          []RefGroup `json:"local"`
	LocalPullRefs  int        `json:"local_pull_refs"`
	RemoteQueried  string     `json:"remote_queried,omitempty"`
	Remote         []RefGroup `json:"remote,omitempty"`
	RemotePullRefs int        `json:"remote_pull_refs"`
	RemoteStatus   string     `json:"remote_status"` // "queried", "not requested" or "SKIPPED: ..."
}

// refNamespace maps a ref name to a namespace label.
func refNamespace(ref string) string {
	switch {
	case strings.HasPrefix(ref, "refs/heads/"):
		return "branches"
	case strings.HasPrefix(ref, "refs/remotes/pull/"), strings.HasPrefix(ref, "refs/pull/"):
		return "pull-request refs"
	case strings.HasPrefix(ref, "refs/remotes/"):
		return "remote-tracking branches"
	case strings.HasPrefix(ref, "refs/tags/"):
		return "tags"
	case strings.HasPrefix(ref, "refs/stash"):
		return "stash"
	}
	parts := strings.SplitN(ref, "/", 3)
	if len(parts) >= 2 {
		return "other: " + parts[0] + "/" + parts[1]
	}
	return "other: " + ref
}

// groupRefs groups ref names by namespace. Pull-request ref names are not
// listed individually (only counted) to keep the report short.
func groupRefs(refs []string) ([]RefGroup, int) {
	groups := map[string]*RefGroup{}
	pulls := 0
	for _, r := range refs {
		ns := refNamespace(r)
		if groups[ns] == nil {
			groups[ns] = &RefGroup{Namespace: ns}
		}
		groups[ns].Count++
		if ns == "pull-request refs" {
			pulls++
			continue
		}
		groups[ns].Names = append(groups[ns].Names, r)
	}
	var out []RefGroup
	for _, g := range groups {
		sort.Strings(g.Names)
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Namespace < out[j].Namespace })
	return out, pulls
}

// scanRefs runs the refs dimension. remote is a remote name, or empty.
func scanRefs(root, remote string) ([]Finding, refsStats, error) {
	var fs []Finding
	var st refsStats
	out, err := runGit(root, "for-each-ref", "--format=%(refname)")
	if err != nil {
		return nil, st, err
	}
	st.Local, st.LocalPullRefs = groupRefs(strings.Fields(string(out)))

	if st.LocalPullRefs > 0 {
		fs = append(fs, Finding{Dimension: "refs", Severity: StatusReview, Scope: "local-refs", Location: "local refs/pull or refs/remotes/pull",
			Rule: "refs-pull-present", Detail: fmt.Sprintf("%d pull-request refs stored locally", st.LocalPullRefs)})
	}

	if remote == "" {
		st.RemoteStatus = "not requested"
		return fs, st, nil
	}
	// Only a configured remote name is accepted, never a URL, so the audit
	// cannot be pointed at an arbitrary address.
	remotes, err := runGit(root, "remote")
	if err != nil {
		return nil, st, err
	}
	known := false
	for _, r := range strings.Fields(string(remotes)) {
		if r == remote {
			known = true
		}
	}
	if !known {
		return nil, st, fmt.Errorf("--remote must name a configured remote")
	}
	lr, err := runGit(root, "ls-remote", "--refs", remote)
	if err != nil {
		st.RemoteStatus = "SKIPPED: remote could not be listed"
		return fs, st, nil
	}
	var names []string
	for _, l := range strings.Split(string(lr), "\n") {
		if f := strings.Fields(l); len(f) == 2 {
			names = append(names, f[1])
		}
	}
	st.RemoteQueried = remote
	st.RemoteStatus = "queried"
	st.Remote, st.RemotePullRefs = groupRefs(names)
	if st.RemotePullRefs > 0 {
		fs = append(fs, Finding{Dimension: "refs", Severity: StatusReview, Scope: "remote-refs", Location: "remote " + remote + " refs/pull/*",
			Rule: "refs-pull-present", Detail: fmt.Sprintf("%d pull-request refs advertised by the remote; they persist if this repository is made public", st.RemotePullRefs)})
	}
	return fs, st, nil
}
