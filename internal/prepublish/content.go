// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package prepublish

// Content and secrets dimensions: scan the tracked files of the checked-out
// tree, then every text blob reachable from any ref (history evidence).

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// Status values (see doc.go).
const (
	StatusPass    = "PASS"
	StatusReview  = "REVIEW"
	StatusFail    = "FAIL"
	StatusSkipped = "SKIPPED"
)

// Finding is one audit observation. It never carries matched content.
type Finding struct {
	Dimension string `json:"dimension"`             // content, secrets, licences, git-metadata or refs
	Severity  string `json:"severity"`              // FAIL or REVIEW
	Scope     string `json:"scope"`                 // tree, history, metadata, local-refs, remote-refs or config
	Location  string `json:"location"`              // file:line, blob:<id> path:line, commit:<id> field, or ref name
	Rule      string `json:"rule"`                  // rule ID
	LineHash  string `json:"line_sha256,omitempty"` // first 12 hex chars of the trimmed-line SHA-256
	Detail    string `json:"detail,omitempty"`      // fixed explanatory text, or a denylist term index
}

// isBinaryContent reports whether data looks binary: a NUL byte in the first
// 8 KiB, or invalid UTF-8 anywhere. Same rule as docscheck.
func isBinaryContent(data []byte) bool {
	sample := data
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	if bytes.IndexByte(sample, 0) >= 0 {
		return true
	}
	return !utf8.Valid(data)
}

// pinKey identifies a pinned fixture line.
type pinKey struct {
	file   string
	sha256 string
	rule   string
}

// scanStats counts what a content scan looked at.
type scanStats struct {
	Files        int `json:"files_listed"`
	Scanned      int `json:"text_files_scanned"`
	Symlinks     int `json:"skipped_symlinks"`
	Binary       int `json:"skipped_binary"`
	Missing      int `json:"skipped_missing"`
	PinsMatched  int `json:"pins_matched"`
	PinsExpected int `json:"pins_expected"`
}

// scanTree scans every file tracked in the index of root and returns content
// and secrets findings separately. Tracked symlinks are never followed.
func scanTree(root string, rules compiledRules, pins []safetyPin) (content, secrets []Finding, stats scanStats, err error) {
	out, err := runGit(root, "ls-files", "-z")
	if err != nil {
		return nil, nil, stats, err
	}
	files := splitZ(out)
	sort.Strings(files)
	stats.Files = len(files)

	pinIndex := map[pinKey]int{}
	pinHits := make([]int, len(pins))
	for i, p := range pins {
		pinIndex[pinKey{p.file, p.sha256, p.rule}] = i
	}
	stats.PinsExpected = len(pins)

	add := func(f Finding) {
		if isSecretRule(f.Rule) {
			secrets = append(secrets, f)
		} else {
			content = append(content, f)
		}
	}

	for _, rel := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		fi, lerr := os.Lstat(full)
		if lerr != nil {
			if errors.Is(lerr, os.ErrNotExist) {
				stats.Missing++
				continue
			}
			return nil, nil, stats, fmt.Errorf("lstat %s: %w", rel, lerr)
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			stats.Symlinks++
			continue
		}
		if !fi.Mode().IsRegular() {
			continue
		}
		data, rerr := os.ReadFile(full)
		if rerr != nil {
			return nil, nil, stats, fmt.Errorf("read %s: %w", rel, rerr)
		}
		if isBinaryContent(data) {
			stats.Binary++
			continue
		}
		stats.Scanned++
		for idx, line := range strings.Split(string(data), "\n") {
			hits := rules.scanLine(line)
			if len(hits) == 0 {
				continue
			}
			h := trimmedLineSHA256(line)
			for _, hit := range hits {
				f := Finding{
					Severity: StatusFail,
					Scope:    "tree",
					Location: fmt.Sprintf("%s:%d", rel, idx+1),
					Rule:     hit.rule,
					LineHash: h[:12],
				}
				if hit.termIdx >= 0 {
					f.Detail = fmt.Sprintf("denylist term #%d", hit.termIdx+1)
				}
				if pi, ok := pinIndex[pinKey{rel, h, hit.rule}]; ok {
					pinHits[pi]++
					f.Severity = StatusReview
					f.Detail = "pinned fixture: " + pins[pi].reason
				}
				if isSecretRule(hit.rule) {
					f.Dimension = "secrets"
				} else {
					f.Dimension = "content"
				}
				add(f)
			}
		}
	}

	present := map[string]bool{}
	for _, rel := range files {
		present[rel] = true
	}
	for i, p := range pins {
		if !present[p.file] {
			// The pinned file is not tracked in the repository under audit
			// (for example a fixture repository), so the pin does not apply.
			stats.PinsExpected--
			continue
		}
		if pinHits[i] > 0 {
			stats.PinsMatched++
			continue
		}
		// A stale pin means the pinned line changed or vanished. Report it
		// in the dimension of its rule, as REVIEW.
		dim := "content"
		if isSecretRule(p.rule) {
			dim = "secrets"
		}
		add(Finding{Dimension: dim, Severity: StatusReview, Scope: "tree", Location: p.file,
			Rule: "stale-pin", LineHash: p.sha256[:12], Detail: "pinned fixture line not found: " + p.reason})
	}
	return content, secrets, stats, nil
}

// historyStats counts blobs examined for history evidence.
type historyStats struct {
	Blobs     int `json:"blobs_reachable_all_refs"`
	Scanned   int `json:"text_blobs_scanned"`
	Binary    int `json:"skipped_binary"`
	HeadBlobs int `json:"blobs_reachable_from_head"`
}

// scanHistory scans every blob reachable from any ref. Findings on blobs
// that are part of the HEAD tree are still listed (scope history) but the
// tree scan is authoritative for the release tree; history findings are
// REVIEW because they matter only if history is published.
//
// Blobs are read with one "git cat-file --batch" process.
func scanHistory(root string, rules compiledRules) (content, secrets []Finding, stats historyStats, err error) {
	all, err := runGit(root, "rev-list", "--objects", "--all")
	if err != nil {
		return nil, nil, stats, err
	}
	head, err := runGit(root, "rev-list", "--objects", "HEAD")
	if err != nil {
		return nil, nil, stats, err
	}
	paths := map[string]string{} // blob id -> first path seen
	var ids []string
	for _, l := range strings.Split(string(all), "\n") {
		if l == "" {
			continue
		}
		id, p, _ := strings.Cut(l, " ")
		if _, seen := paths[id]; !seen {
			paths[id] = p
			ids = append(ids, id)
		}
	}
	headSet := map[string]bool{}
	for _, l := range strings.Split(string(head), "\n") {
		id, _, _ := strings.Cut(l, " ")
		headSet[id] = true
	}

	batch, err := catFileBatch(root, ids)
	if err != nil {
		return nil, nil, stats, err
	}
	for _, id := range ids {
		obj, ok := batch[id]
		if !ok || obj.typ != "blob" {
			continue
		}
		stats.Blobs++
		if headSet[id] {
			stats.HeadBlobs++
		}
		if isBinaryContent(obj.data) {
			stats.Binary++
			continue
		}
		stats.Scanned++
		for idx, line := range strings.Split(string(obj.data), "\n") {
			for _, hit := range rules.scanLine(line) {
				h := trimmedLineSHA256(line)
				p := paths[id]
				if p == "" {
					p = "(no path)"
				}
				f := Finding{
					Severity: StatusReview,
					Scope:    "history",
					Location: fmt.Sprintf("blob:%s %s:%d", id[:12], p, idx+1),
					Rule:     hit.rule,
					LineHash: h[:12],
				}
				if headSet[id] {
					f.Detail = "blob is reachable from HEAD"
				} else {
					f.Detail = "blob is reachable only from refs other than HEAD"
				}
				if hit.termIdx >= 0 {
					f.Detail += fmt.Sprintf("; denylist term #%d", hit.termIdx+1)
				}
				if isSecretRule(hit.rule) {
					f.Dimension = "secrets"
					secrets = append(secrets, f)
				} else {
					f.Dimension = "content"
					content = append(content, f)
				}
			}
		}
	}
	return content, secrets, stats, nil
}

// catObject is one object returned by git cat-file --batch.
type catObject struct {
	typ  string
	data []byte
}

// catFileBatch reads the objects named by ids with a single
// "git cat-file --batch" process and returns them keyed by object ID.
// Missing objects are omitted.
func catFileBatch(root string, ids []string) (map[string]catObject, error) {
	res := map[string]catObject{}
	if len(ids) == 0 {
		return res, nil
	}
	cmd := exec.Command("git", "cat-file", "--batch")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")
	cmd.Stdin = strings.NewReader(strings.Join(ids, "\n") + "\n")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git cat-file --batch failed: %w", err)
	}
	b := out.Bytes()
	for len(b) > 0 {
		nl := bytes.IndexByte(b, '\n')
		if nl < 0 {
			break
		}
		header := string(b[:nl])
		b = b[nl+1:]
		fields := strings.Fields(header)
		if len(fields) == 2 && fields[1] == "missing" {
			continue
		}
		if len(fields) != 3 {
			return nil, errors.New("git cat-file --batch: unexpected header")
		}
		var size int
		if _, err := fmt.Sscanf(fields[2], "%d", &size); err != nil || size < 0 || size > len(b) {
			return nil, errors.New("git cat-file --batch: bad size")
		}
		res[fields[0]] = catObject{typ: fields[1], data: b[:size]}
		b = b[size:]
		if len(b) > 0 && b[0] == '\n' {
			b = b[1:]
		}
	}
	return res, nil
}
