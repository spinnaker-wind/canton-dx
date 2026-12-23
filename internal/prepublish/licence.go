// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package prepublish

// Licences dimension.
//
// A licence violation (severity FAIL) is any of:
//
//	licence-root-missing       no regular file named LICENSE at the repository root
//	licence-root-mismatch      root LICENSE is not the Apache License, Version 2.0
//	licence-spdx-unexpected    an SPDX-License-Identifier declaration line (a
//	                           line whose text before the tag is only comment
//	                           markers) in a tracked text file names a licence
//	                           other than Apache-2.0
//	licence-policy-missing     go.mod lists third-party modules (or go.sum lists
//	                           modules) but tooling/deps-policy.txt is absent
//	licence-policy-malformed   a policy row does not have exactly five
//	                           '|'-separated fields
//	licence-module-unreviewed  a module version in go.mod or go.sum has no
//	                           covering row in tooling/deps-policy.txt
//	licence-module-forbidden   the policy row for a module names a licence
//	                           outside the permitted set
//	licence-module-text-mismatch  the LICENSE file of a cached module does not
//	                           look like the licence named in its policy row
//
// Review items (severity REVIEW):
//
//	licence-notice-missing     no NOTICE file at the repository root
//	licence-module-mpl-review  a module is licensed MPL-2.0, which the policy
//	                           allows only under its review flag
//	licence-module-text-unchecked  the module cache does not hold the module, so
//	                           its LICENSE text was not compared
//
// Mentions of copyleft licence names in prose (for example a contribution
// guide that says dependencies must not be AGPL) are not declarations and are
// not violations; only SPDX-License-Identifier lines are treated as licence
// declarations of files in the tree.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// permittedLicences is the permissive set of tooling/deps-policy.txt.
var permittedLicences = map[string]bool{
	"Apache-2.0":   true,
	"MIT":          true,
	"BSD-2-Clause": true,
	"BSD-3-Clause": true,
	"ISC":          true,
}

// apacheMarkers are phrases that must all appear in the Apache License,
// Version 2.0 text.
var apacheMarkers = []string{
	"Apache License",
	"Version 2.0, January 2004",
	"http://www.apache.org/licenses/",
	"TERMS AND CONDITIONS FOR USE, REPRODUCTION, AND DISTRIBUTION",
}

// licenceTextMarkers maps a policy SPDX licence to phrases that identify its
// licence text.
var licenceTextMarkers = map[string][]string{
	"Apache-2.0":   {"Apache License", "Version 2.0"},
	"MIT":          {"Permission is hereby granted, free of charge"},
	"BSD-3-Clause": {"Redistribution and use in source and binary forms", "Neither the name"},
	"BSD-2-Clause": {"Redistribution and use in source and binary forms"},
	"ISC":          {"Permission to use, copy, modify, and/or distribute"},
	"MPL-2.0":      {"Mozilla Public License"},
}

// spdxTagRe finds the SPDX licence tag on a line.
var spdxTagRe = regexp.MustCompile(`SPDX-License-Identifier:`)

// spdxRe captures the identifier that follows the SPDX licence tag.
var spdxRe = regexp.MustCompile(`SPDX-License-Identifier:\s*([^\s]+)`)

// commentPrefixOnly reports whether s consists only of whitespace and
// comment-opening markers used by the repository's file types
// (//, #, /*, *, <!--, --, ;).
func commentPrefixOnly(s string) bool {
	t := strings.TrimSpace(s)
	for _, m := range []string{"//", "/*", "#", "<!--", "--", ";", "*"} {
		t = strings.ReplaceAll(t, m, "")
	}
	return strings.TrimSpace(t) == ""
}

// licenceStats summarises the licence scan.
type licenceStats struct {
	RootLicence     string `json:"root_licence"`
	NoticePresent   bool   `json:"notice_present"`
	SPDXLines       int    `json:"spdx_declaration_lines"`
	Modules         int    `json:"modules_in_go_mod_and_go_sum"`
	PolicyRows      int    `json:"policy_rows"`
	ModulesTextSeen int    `json:"modules_licence_text_checked"`
}

// policyRow is one parsed row of tooling/deps-policy.txt.
type policyRow struct {
	module  string
	version string // exact version, range "vA:vB", or local-replace-reviewed
	spdx    string
	line    int
}

// scanLicences runs the licences dimension. files is the tracked file list.
func scanLicences(root string) ([]Finding, licenceStats, error) {
	var fs []Finding
	var st licenceStats
	fail := func(loc, rule, detail string) {
		fs = append(fs, Finding{Dimension: "licences", Severity: StatusFail, Scope: "tree", Location: loc, Rule: rule, Detail: detail})
	}
	review := func(loc, rule, detail string) {
		fs = append(fs, Finding{Dimension: "licences", Severity: StatusReview, Scope: "tree", Location: loc, Rule: rule, Detail: detail})
	}

	// 1. Root LICENSE.
	lf := filepath.Join(root, "LICENSE")
	if fi, err := os.Lstat(lf); err != nil || !fi.Mode().IsRegular() {
		st.RootLicence = "missing"
		fail("LICENSE", "licence-root-missing", "root LICENSE file is missing or not a regular file")
	} else if data, err := os.ReadFile(lf); err != nil {
		st.RootLicence = "unreadable"
		fail("LICENSE", "licence-root-missing", "root LICENSE file cannot be read")
	} else {
		ok := true
		for _, m := range apacheMarkers {
			if !strings.Contains(string(data), m) {
				ok = false
			}
		}
		if ok {
			st.RootLicence = "Apache-2.0"
		} else {
			st.RootLicence = "other"
			fail("LICENSE", "licence-root-mismatch", "root LICENSE is not the Apache License, Version 2.0")
		}
	}

	// 2. Root NOTICE (review only).
	if fi, err := os.Lstat(filepath.Join(root, "NOTICE")); err == nil && fi.Mode().IsRegular() {
		st.NoticePresent = true
	} else {
		review("NOTICE", "licence-notice-missing", "root NOTICE file is missing")
	}

	// 3. SPDX declarations in tracked text files.
	out, err := runGit(root, "ls-files", "-z")
	if err != nil {
		return nil, st, err
	}
	for _, rel := range splitZ(out) {
		full := filepath.Join(root, filepath.FromSlash(rel))
		fi, err := os.Lstat(full)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(full)
		if err != nil || isBinaryContent(data) {
			continue
		}
		for i, line := range strings.Split(string(data), "\n") {
			// Only a declaration line counts: the text before the tag is
			// whitespace and comment markers only. A mention inside code, a
			// string literal or prose is not a licence declaration.
			loc := spdxTagRe.FindStringIndex(line)
			if loc == nil || !commentPrefixOnly(line[:loc[0]]) {
				continue
			}
			m := spdxRe.FindStringSubmatch(line[loc[0]:])
			if m == nil {
				continue
			}
			st.SPDXLines++
			id := strings.Trim(m[1], "`\"'.,;:)*")
			if id != "Apache-2.0" {
				fail(fmt.Sprintf("%s:%d", rel, i+1), "licence-spdx-unexpected", "SPDX identifier is not Apache-2.0")
			}
		}
	}

	// 4. Modules in go.mod and go.sum against tooling/deps-policy.txt.
	modules, err := moduleVersions(root)
	if err != nil {
		return nil, st, err
	}
	st.Modules = len(modules)
	rows, malformed, policyPresent, err := readPolicy(root)
	if err != nil {
		return nil, st, err
	}
	st.PolicyRows = len(rows)
	for _, ln := range malformed {
		fail(fmt.Sprintf("tooling/deps-policy.txt:%d", ln), "licence-policy-malformed", "policy row does not have five fields")
	}
	if !policyPresent && len(modules) > 0 {
		fail("tooling/deps-policy.txt", "licence-policy-missing", "third-party modules are listed but the licence policy file is absent")
	}
	cache := moduleCacheDir(root)
	for _, mv := range modules {
		var matched []policyRow
		for _, r := range rows {
			if r.module == mv.module && policyCovers(r.version, mv.version) {
				matched = append(matched, r)
			}
		}
		loc := "module " + mv.module + "@" + mv.version
		if len(matched) == 0 {
			if policyPresent {
				fail(loc, "licence-module-unreviewed", "no row in tooling/deps-policy.txt covers this module version")
			}
			continue
		}
		spdx := matched[0].spdx
		switch {
		case permittedLicences[spdx]:
		case spdx == "MPL-2.0":
			review(loc, "licence-module-mpl-review", "MPL-2.0 is allowed only with the policy review flag")
		default:
			fail(loc, "licence-module-forbidden", "policy licence is outside the permitted set")
		}
		// Compare with the cached LICENSE text when available.
		text, ok := cachedLicenceText(cache, mv.module, mv.version)
		if !ok {
			review(loc, "licence-module-text-unchecked", "module not present in the local module cache; LICENSE text not compared")
			continue
		}
		st.ModulesTextSeen++
		if markers, known := licenceTextMarkers[spdx]; known && !containsAll(text, markers) {
			fail(loc, "licence-module-text-mismatch", "cached LICENSE text does not match the policy licence "+spdx)
		}
	}
	return fs, st, nil
}

// containsAll reports whether s contains every marker.
func containsAll(s string, markers []string) bool {
	for _, m := range markers {
		if !strings.Contains(s, m) {
			return false
		}
	}
	return true
}

// moduleVersion is one third-party module version.
type moduleVersion struct {
	module  string
	version string
}

// moduleVersions lists every module version named in go.mod require lines
// and in go.sum (the "/go.mod" suffix of go.sum lines is removed). The main
// module itself is not included.
func moduleVersions(root string) ([]moduleVersion, error) {
	set := map[moduleVersion]bool{}
	if data, err := os.ReadFile(filepath.Join(root, "go.mod")); err == nil {
		inBlock := false
		for _, raw := range strings.Split(string(data), "\n") {
			l := strings.TrimSpace(raw)
			if i := strings.Index(l, "//"); i >= 0 {
				l = strings.TrimSpace(l[:i])
			}
			switch {
			case l == "require (":
				inBlock = true
				continue
			case inBlock && l == ")":
				inBlock = false
				continue
			case strings.HasPrefix(l, "require "):
				l = strings.TrimSpace(strings.TrimPrefix(l, "require "))
			case !inBlock:
				continue
			}
			f := strings.Fields(l)
			if len(f) >= 2 {
				set[moduleVersion{f[0], f[1]}] = true
			}
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if data, err := os.ReadFile(filepath.Join(root, "go.sum")); err == nil {
		for _, raw := range strings.Split(string(data), "\n") {
			f := strings.Fields(raw)
			if len(f) < 3 {
				continue
			}
			set[moduleVersion{f[0], strings.TrimSuffix(f[1], "/go.mod")}] = true
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	var out []moduleVersion
	for mv := range set {
		out = append(out, mv)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].module != out[j].module {
			return out[i].module < out[j].module
		}
		return out[i].version < out[j].version
	})
	return out, nil
}

// readPolicy parses tooling/deps-policy.txt. It returns the rows, the line
// numbers of malformed rows, and whether the file exists.
func readPolicy(root string) (rows []policyRow, malformed []int, present bool, err error) {
	data, err := os.ReadFile(filepath.Join(root, "tooling", "deps-policy.txt"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, false, nil
		}
		return nil, nil, false, err
	}
	for i, raw := range strings.Split(string(data), "\n") {
		l := strings.TrimSpace(raw)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		f := strings.Split(l, "|")
		if len(f) != 5 {
			malformed = append(malformed, i+1)
			continue
		}
		rows = append(rows, policyRow{
			module:  strings.TrimSpace(f[0]),
			version: strings.TrimSpace(f[1]),
			spdx:    strings.TrimSpace(f[2]),
			line:    i + 1,
		})
	}
	return rows, malformed, true, nil
}

// policyCovers reports whether a policy version field covers version v.
// Exact match, or an inclusive release range "vA.B.C:vX.Y.Z".
func policyCovers(field, v string) bool {
	if field == v {
		return true
	}
	lo, hi, ok := strings.Cut(field, ":")
	if !ok {
		return false
	}
	return compareVersions(lo, v) <= 0 && compareVersions(v, hi) <= 0
}

// versionPart returns component i (0=major, 1=minor, 2=patch) of a
// "vMAJOR.MINOR.PATCH" string as a number; missing or non-numeric parts are 0.
func versionPart(v string, i int) int {
	parts := strings.SplitN(strings.TrimPrefix(v, "v"), ".", 3)
	if i >= len(parts) {
		return 0
	}
	n, err := strconv.Atoi(strings.SplitN(parts[i], "-", 2)[0])
	if err != nil {
		return 0
	}
	return n
}

// compareVersions compares two "vMAJOR.MINOR.PATCH" strings numerically.
func compareVersions(a, b string) int {
	for i := 0; i < 3; i++ {
		x, y := versionPart(a, i), versionPart(b, i)
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

// moduleCacheDir returns the Go module cache directory without running the go
// tool: GOMODCACHE, else GOPATH/pkg/mod, else ~/go/pkg/mod.
func moduleCacheDir(root string) string {
	if v := os.Getenv("GOMODCACHE"); v != "" {
		return v
	}
	if v := os.Getenv("GOPATH"); v != "" {
		return filepath.Join(filepath.SplitList(v)[0], "pkg", "mod")
	}
	if h, err := os.UserHomeDir(); err == nil {
		return filepath.Join(h, "go", "pkg", "mod")
	}
	return ""
}

// escapeModulePath applies the module cache case encoding: each upper-case
// letter X becomes "!" plus lower-case x.
func escapeModulePath(p string) string {
	var b strings.Builder
	for _, c := range p {
		if c >= 'A' && c <= 'Z' {
			b.WriteByte('!')
			b.WriteRune(c + ('a' - 'A'))
			continue
		}
		b.WriteRune(c)
	}
	return b.String()
}

// cachedLicenceText returns the text of the LICENSE (or LICENCE, COPYING)
// file at the root of a cached module.
func cachedLicenceText(cache, module, version string) (string, bool) {
	if cache == "" {
		return "", false
	}
	dir := filepath.Join(cache, filepath.FromSlash(escapeModulePath(module)+"@"+escapeModulePath(version)))
	for _, name := range []string{"LICENSE", "LICENSE.txt", "LICENSE.md", "LICENCE", "COPYING"} {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
			return string(data), true
		}
	}
	return "", false
}
