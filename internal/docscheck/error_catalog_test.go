// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package docscheck

// Generated error catalog reference and its drift checks (milestone M5,
// slice M5-S3b, the error catalog part of criterion M5-X3 of ADR 0011:
// "CLI reference, exit codes, schema references, MCP tool reference and
// error catalog are regenerated in memory and equal the committed
// pages").
//
// docs/reference/error-catalog.md is generated, never written by hand.
// The generator lives in this test file, so it is test-only and changes
// no runtime behaviour. It reads the catalog compiled into cdx through
// errcatalog.Embedded() and renders, in catalog order, every field an
// entry has:
//
//   - an overview table: code, cdx category, Canton category with its id
//     and gRPC status, summary;
//   - for every entry: a field table (code, cdx category, Canton
//     category, Canton category id, gRPC status), the summary, the cause,
//     the remediation steps in order, the documentation and source links,
//     the signal phrases and the corpus cases.
//
// The catalog has no retryability or exit-code field, so the page shows
// none.
//
// TestErrorCatalogReferenceNoDrift regenerates the page in memory and
// requires the committed docs/reference/error-catalog.md to be
// byte-for-byte equal, requires every catalog code to appear in it, and
// checks that two generations give the same bytes.
//
// TestErrorCatalogDocTableMatches checks the hand-written table "The ten
// entries" in docs/error-catalog.md against the same catalog: the table
// must list exactly the catalog codes, once each, and for each code the
// cdx category and the Canton category with its id and gRPC status must
// match the catalog. Its heading counts the entries in words ("The ten
// entries"), and that number must equal the number of catalog entries.
//
// TestErrorCatalogPlantedTwins is the planted failing twin for both
// checks. It changes the catalog entries or one of the two pages in
// memory, one defect at a time, and requires the matching check to report
// it.
//
// Regeneration: when the catalog changes on purpose, rewrite the page
// with
//
//	CDX_UPDATE_ERROR_REF=1 go test ./internal/docscheck -run TestErrorCatalogReferenceNoDrift
//
// and commit the result. The variable is read only by this test.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/errcatalog"
)

// errorRefRel is the generated page, relative to the repository root.
const errorRefRel = "docs/reference/error-catalog.md"

// errorDocRel is the hand-written error catalog page.
const errorDocRel = "docs/error-catalog.md"

// embeddedEntries returns the entries of the built-in catalog, in file
// order.
func embeddedEntries(t *testing.T) []errcatalog.Entry {
	t.Helper()
	c, err := errcatalog.Embedded()
	if err != nil {
		t.Fatalf("errcatalog.Embedded: %v", err)
	}
	return c.Entries()
}

// codeListOrDash returns the strings as inline code spans joined by ", ",
// or "-" when there are none.
func codeListOrDash(list []string) string {
	if len(list) == 0 {
		return "-"
	}
	return codeList(list)
}

// renderErrorCatalog renders the generated page.
func renderErrorCatalog(entries []errcatalog.Entry) string {
	var b strings.Builder
	b.WriteString("# cdx error catalog reference\n\n")
	b.WriteString("<!-- Generated file. Do not edit by hand. See the note below. -->\n\n")
	b.WriteString("**Who this is for / You will need.** Anyone who reads a Canton or Daml\n")
	b.WriteString("ledger error and wants every entry of the error catalog built into\n")
	b.WriteString("`cdx`, with all of its fields, on one page. You need nothing but a text\n")
	b.WriteString("editor. Reading this page does not contact a ledger or a network.\n\n")
	b.WriteString("This page is **generated** from the error catalog built into the `cdx`\n")
	b.WriteString("binary (`internal/errcatalog/catalog.yaml`, read through\n")
	b.WriteString("`errcatalog.Embedded()`). It is generated, so edits made here are overwritten. The\n")
	b.WriteString("test `TestErrorCatalogReferenceNoDrift` in\n")
	b.WriteString("`internal/docscheck/error_catalog_test.go` regenerates it in memory and\n")
	b.WriteString("fails when the committed page differs. After a deliberate change to the\n")
	b.WriteString("catalog, regenerate it with\n")
	b.WriteString("`CDX_UPDATE_ERROR_REF=1 go test ./internal/docscheck -run TestErrorCatalogReferenceNoDrift`\n")
	b.WriteString("and commit the result.\n\n")
	b.WriteString("See [error-catalog.md](../error-catalog.md) for what the catalog is for,\n")
	b.WriteString("the rules of its file and how `cdx explain` uses it.\n\n")

	fmt.Fprintf(&b, "## Entries\n\nThe catalog holds %d entries.\n\n", len(entries))
	b.WriteString("| Code | cdx category | Canton category (id, gRPC status) | Summary |\n|---|---|---|---|\n")
	for _, e := range entries {
		fmt.Fprintf(&b, "| [`%s`](#%s) | %s | %s (%d, %s) | %s |\n", e.Code, strings.ToLower(e.Code), mdText(string(e.Category)), mdText(e.CantonCategory), e.CantonCategoryID, mdText(e.GRPCStatus), mdText(e.Summary))
	}
	b.WriteString("\n")

	for _, e := range entries {
		fmt.Fprintf(&b, "## %s\n\n", e.Code)
		b.WriteString("| Field | Value |\n|---|---|\n")
		fmt.Fprintf(&b, "| Code | %s |\n", codeSpan(e.Code))
		fmt.Fprintf(&b, "| cdx category | %s |\n", codeSpan(string(e.Category)))
		fmt.Fprintf(&b, "| Canton category | %s |\n", codeSpan(e.CantonCategory))
		fmt.Fprintf(&b, "| Canton category id | %d |\n", e.CantonCategoryID)
		fmt.Fprintf(&b, "| gRPC status | %s |\n", codeSpan(e.GRPCStatus))
		fmt.Fprintf(&b, "| Documentation | %s |\n", e.DocsURL)
		fmt.Fprintf(&b, "| Source | %s |\n", e.SourceURL)
		fmt.Fprintf(&b, "| Signals | %s |\n", codeListOrDash(e.Signals))
		fmt.Fprintf(&b, "| Corpus cases | %s |\n\n", codeListOrDash(e.Corpus))
		b.WriteString("**Summary.** " + mdText(e.Summary) + "\n\n")
		b.WriteString("**Cause.** " + mdText(e.Cause) + "\n\n")
		b.WriteString("**Remediation.**\n\n")
		for i, r := range e.Remediation {
			fmt.Fprintf(&b, "%d. %s\n", i+1, mdText(r))
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

// errorRefProblems compares the committed generated page with the catalog
// entries: a code the page does not name, and any difference between the
// committed bytes and the regenerated page.
func errorRefProblems(committed string, entries []errcatalog.Entry) []string {
	var problems []string
	for _, e := range entries {
		if !strings.Contains(committed, codeSpan(e.Code)) {
			problems = append(problems, fmt.Sprintf("%s does not name code %s", errorRefRel, e.Code))
		}
	}
	if gen := renderErrorCatalog(entries); committed != gen {
		problems = append(problems, fmt.Sprintf("%s differs from the generated reference (%s); regenerate it with CDX_UPDATE_ERROR_REF=1", errorRefRel, firstDiff(committed, gen)))
	}
	return problems
}

// errorDocRow matches one row of the entries table of docs/error-catalog.md:
// | `code` | category | Canton category (id, gRPC status) | meaning |
var errorDocRow = regexp.MustCompile("^\\| `([A-Z][A-Z0-9_]{2,63})` \\| ([a-z_]+) \\| (.+) \\(([0-9]+), ([A-Z_]+)\\) \\| .*\\|$")

// errorDocHeading matches the heading that counts the entries, for example
// "## The ten entries".
var errorDocHeading = regexp.MustCompile("^## The ([a-z]+) entries$")

// numberWords maps the English number words 1 to 30 to their value.
var numberWords = func() map[string]int {
	m := map[string]int{}
	ones := []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen"}
	for i, w := range ones {
		m[w] = i
	}
	tens := map[string]int{"twenty": 20, "thirty": 30}
	for tw, tv := range tens {
		m[tw] = tv
		for i := 1; i < 10 && tv+i <= 30; i++ {
			m[tw+"-"+ones[i]] = tv + i
		}
	}
	return m
}()

// errorDocTableProblems checks the entries table of the hand-written page
// doc against the catalog entries.
func errorDocTableProblems(doc string, entries []errcatalog.Entry) []string {
	var problems []string
	type row struct {
		category, canton, grpc string
		id                     int
	}
	rows := map[string]row{}
	var order []string
	headingCount := -1
	headingSeen := false
	for _, line := range strings.Split(doc, "\n") {
		if m := errorDocHeading.FindStringSubmatch(line); m != nil {
			headingSeen = true
			if n, ok := numberWords[m[1]]; ok {
				headingCount = n
			} else {
				headingCount = -2
			}
			continue
		}
		m := errorDocRow.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		id, _ := strconv.Atoi(m[4])
		if _, dup := rows[m[1]]; dup {
			problems = append(problems, fmt.Sprintf("%s lists code %s more than once", errorDocRel, m[1]))
			continue
		}
		rows[m[1]] = row{category: m[2], canton: m[3], id: id, grpc: m[5]}
		order = append(order, m[1])
	}
	if len(rows) == 0 {
		problems = append(problems, fmt.Sprintf("%s has no entries table rows", errorDocRel))
	}
	byCode := map[string]errcatalog.Entry{}
	for _, e := range entries {
		byCode[e.Code] = e
		r, ok := rows[e.Code]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s does not list catalog code %s", errorDocRel, e.Code))
			continue
		}
		if r.category != string(e.Category) {
			problems = append(problems, fmt.Sprintf("%s: %s has cdx category %q, catalog has %q", errorDocRel, e.Code, r.category, e.Category))
		}
		if r.canton != e.CantonCategory || r.id != e.CantonCategoryID || r.grpc != e.GRPCStatus {
			problems = append(problems, fmt.Sprintf("%s: %s has Canton category %q (%d, %s), catalog has %q (%d, %s)", errorDocRel, e.Code, r.canton, r.id, r.grpc, e.CantonCategory, e.CantonCategoryID, e.GRPCStatus))
		}
	}
	for _, code := range order {
		if _, ok := byCode[code]; !ok {
			problems = append(problems, fmt.Sprintf("%s lists code %s, which is not in the catalog", errorDocRel, code))
		}
	}
	switch {
	case !headingSeen:
		problems = append(problems, fmt.Sprintf("%s has no \"## The <number> entries\" heading", errorDocRel))
	case headingCount == -2:
		problems = append(problems, fmt.Sprintf("%s: the entries heading does not use a known number word", errorDocRel))
	case headingCount != len(entries):
		problems = append(problems, fmt.Sprintf("%s: the entries heading counts %d, the catalog holds %d", errorDocRel, headingCount, len(entries)))
	}
	return problems
}

// readRepoFile reads a repository file relative to the root.
func readRepoFile(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root(t), filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestErrorCatalogReferenceNoDrift checks the committed generated page
// against the built-in catalog.
func TestErrorCatalogReferenceNoDrift(t *testing.T) {
	entries := embeddedEntries(t)
	gen := renderErrorCatalog(entries)
	if gen2 := renderErrorCatalog(embeddedEntries(t)); gen != gen2 {
		t.Fatal("two generations of the error catalog reference differ; the generator is not deterministic")
	}
	p := filepath.Join(root(t), filepath.FromSlash(errorRefRel))
	if os.Getenv("CDX_UPDATE_ERROR_REF") == "1" {
		if err := os.WriteFile(p, []byte(gen), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s", errorRefRel)
	}
	for _, pr := range errorRefProblems(readRepoFile(t, errorRefRel), entries) {
		t.Error(pr)
	}
}

// TestErrorCatalogDocTableMatches checks the entries table of the
// hand-written docs/error-catalog.md against the built-in catalog.
func TestErrorCatalogDocTableMatches(t *testing.T) {
	for _, pr := range errorDocTableProblems(readRepoFile(t, errorDocRel), embeddedEntries(t)) {
		t.Error(pr)
	}
}

// TestErrorCatalogPlantedTwins plants one defect at a time in a copy of the
// catalog entries, of the generated page or of docs/error-catalog.md, and
// requires the matching check to report it. The unplanted cases must
// report nothing.
func TestErrorCatalogPlantedTwins(t *testing.T) {
	base := embeddedEntries(t)
	genPage := renderErrorCatalog(base)
	doc := readRepoFile(t, errorDocRel)

	clone := func() []errcatalog.Entry {
		out := make([]errcatalog.Entry, len(base))
		copy(out, base)
		return out
	}
	edit := func(t *testing.T, s, old, repl string) string {
		t.Helper()
		r, ok := replaceOnce(s, old, repl)
		if !ok {
			t.Fatalf("plant text %q not found", old)
		}
		return r
	}
	idx := func(code string) int {
		for i, e := range base {
			if e.Code == code {
				return i
			}
		}
		t.Fatalf("code %s not in catalog", code)
		return -1
	}

	for _, tc := range []struct {
		name    string
		table   bool                      // check the hand-written table instead of the generated page
		entries func() []errcatalog.Entry // changed entries, nil for unchanged
		page    func(t *testing.T) string // changed page, nil for unchanged
		want    []string
	}{
		{name: "generated page unplanted"},
		{name: "table unplanted", table: true},
		{
			name: "generated page: new catalog entry",
			entries: func() []errcatalog.Entry {
				e := clone()[0]
				e.Code = "PLANTED_NEW_CODE"
				return append(clone(), e)
			},
			want: []string{"does not name code PLANTED_NEW_CODE", "differs from the generated reference"},
		},
		{
			name:    "generated page: catalog entry removed",
			entries: func() []errcatalog.Entry { return clone()[1:] },
			want:    []string{"differs from the generated reference"},
		},
		{
			name: "generated page: changed summary",
			entries: func() []errcatalog.Entry {
				c := clone()
				c[0].Summary = "Planted summary."
				return c
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "generated page: changed category",
			entries: func() []errcatalog.Entry {
				c := clone()
				c[0].Category = "policy"
				return c
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "generated page: changed cause",
			entries: func() []errcatalog.Entry {
				c := clone()
				c[1].Cause = "Planted cause."
				return c
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "generated page: changed remediation step",
			entries: func() []errcatalog.Entry {
				c := clone()
				c[2].Remediation = append([]string{"Planted step."}, c[2].Remediation...)
				return c
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "generated page: changed gRPC status",
			entries: func() []errcatalog.Entry {
				c := clone()
				c[3].GRPCStatus = "PLANTED"
				return c
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "generated page: changed signals",
			entries: func() []errcatalog.Entry {
				c := clone()
				i := idx("PACKAGE_NOT_FOUND")
				c[i].Signals = append(append([]string{}, c[i].Signals...), "planted signal phrase")
				return c
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "generated page: changed corpus list",
			entries: func() []errcatalog.Entry {
				c := clone()
				i := idx("CONTRACT_NOT_FOUND")
				c[i].Corpus = nil
				return c
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "generated page: changed docs link",
			entries: func() []errcatalog.Entry {
				c := clone()
				c[4].DocsURL = "https://docs.canton.network/planted"
				return c
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "generated page: one word edited",
			page: func(t *testing.T) string {
				return edit(t, genPage, "# cdx error catalog reference", "# cdx error catalogs reference")
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "generated page: entry section deleted",
			page: func(t *testing.T) string {
				i := strings.Index(genPage, "\n## PERMISSION_DENIED\n")
				j := strings.Index(genPage, "\n## DAML_AUTHORIZATION_ERROR\n")
				if i < 0 || j < 0 || j < i {
					t.Fatal("entry sections not found")
				}
				return genPage[:i] + genPage[j:]
			},
			want: []string{"differs from the generated reference"},
		},
		{
			name: "generated page: missing trailing newline",
			page: func(t *testing.T) string { return strings.TrimSuffix(genPage, "\n") },
			want: []string{"differs from the generated reference"},
		},
		{
			name: "generated page: empty",
			page: func(t *testing.T) string { return "" },
			want: []string{"does not name code", "differs from the generated reference"},
		},
		{
			name:  "table: row removed",
			table: true,
			page: func(t *testing.T) string {
				var keep []string
				for _, l := range strings.Split(doc, "\n") {
					if !strings.HasPrefix(l, "| `CONTRACT_NOT_ACTIVE` |") {
						keep = append(keep, l)
					}
				}
				return strings.Join(keep, "\n")
			},
			want: []string{"does not list catalog code CONTRACT_NOT_ACTIVE"},
		},
		{
			name:  "table: stale extra row",
			table: true,
			page: func(t *testing.T) string {
				return edit(t, doc, "| `UNAUTHENTICATED` |", "| `PLANTED_STALE_CODE` | input | SomeCategory (1, CANCELLED) | stale. |\n| `UNAUTHENTICATED` |")
			},
			want: []string{"lists code PLANTED_STALE_CODE, which is not in the catalog"},
		},
		{
			name:  "table: changed cdx category",
			table: true,
			page: func(t *testing.T) string {
				return edit(t, doc, "| `CONTRACT_NOT_FOUND` | not_found |", "| `CONTRACT_NOT_FOUND` | contention |")
			},
			want: []string{"CONTRACT_NOT_FOUND has cdx category \"contention\", catalog has \"not_found\""},
		},
		{
			name:  "table: changed Canton category id",
			table: true,
			page: func(t *testing.T) string {
				return edit(t, doc, "ContentionOnSharedResources (2, ABORTED)", "ContentionOnSharedResources (3, ABORTED)")
			},
			want: []string{"LOCAL_VERDICT_LOCKED_CONTRACTS has Canton category"},
		},
		{
			name:  "table: changed gRPC status",
			table: true,
			page: func(t *testing.T) string {
				return edit(t, doc, "InvalidIndependentOfSystemState (8, INVALID_ARGUMENT) | A create", "InvalidIndependentOfSystemState (8, NOT_FOUND) | A create")
			},
			want: []string{"TEMPLATE_PRECONDITION_VIOLATED has Canton category"},
		},
		{
			name:  "table: duplicate row",
			table: true,
			page: func(t *testing.T) string {
				return edit(t, doc, "| `PERMISSION_DENIED` |", "| `UNAUTHENTICATED` | authorization | AuthInterceptorInvalidAuthenticationCredentials (6, UNAUTHENTICATED) | dup. |\n| `PERMISSION_DENIED` |")
			},
			want: []string{"lists code UNAUTHENTICATED more than once"},
		},
		{
			name:  "table: new catalog entry not listed",
			table: true,
			entries: func() []errcatalog.Entry {
				e := clone()[0]
				e.Code = "PLANTED_NEW_CODE"
				return append(clone(), e)
			},
			want: []string{"does not list catalog code PLANTED_NEW_CODE", "entries heading counts 10, the catalog holds 11"},
		},
		{
			name:  "table: heading count wrong",
			table: true,
			page:  func(t *testing.T) string { return edit(t, doc, "## The ten entries", "## The nine entries") },
			want:  []string{"entries heading counts 9, the catalog holds 10"},
		},
		{
			name:  "table: heading missing",
			table: true,
			page:  func(t *testing.T) string { return edit(t, doc, "## The ten entries", "## Entries") },
			want:  []string{"has no \"## The <number> entries\" heading"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries := base
			if tc.entries != nil {
				entries = tc.entries()
			}
			page := genPage
			if tc.table {
				page = doc
			}
			if tc.page != nil {
				page = tc.page(t)
				if page == genPage || page == doc {
					t.Fatal("page plant changed nothing")
				}
			}
			var problems []string
			if tc.table {
				problems = errorDocTableProblems(page, entries)
			} else {
				problems = errorRefProblems(page, entries)
			}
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
