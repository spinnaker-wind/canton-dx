// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcppolicy

// This file reads the policy file and parses it strictly.
//
// # Where the file is read from
//
// The host names the file on the command line with an absolute path. The
// path is split into its directory and its last element ([SplitPath]); the
// host opens that directory with mcpfs.Open and mcpfs.SafeReader, because
// guard G2 lets only internal/mcpfs call internal/safeio and only the host
// choose a directory; and [Load] reads the file through the opened
// directory's ReadFile, the confined reader seam of design note section 8
// item 7. That reader refuses a symbolic link, a FIFO, a directory, a device
// or any other non-regular file, refuses a file with more than one hard
// link, and reads at most MaxFileBytes bytes. The directory itself is
// trusted because the host chose it, exactly as the workspace directory is.
//
// # Strict JSON
//
// encoding/json accepts duplicate keys (the last one wins) and ignores
// unknown keys unless told otherwise, so the file is first walked token by
// token: every object is checked for repeated keys, and a second JSON value
// after the first is refused. Only then is the document decoded into a
// closed set of keys, and every value is checked for its type and range.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/mcpfs"
)

// SplitPath checks that path is an absolute path that names a file and
// splits it into the directory that holds the file and the file's own name.
// The host (cmd/cdx/mcpcmd.go) opens the directory with mcpfs.Open and the
// production reader, the one place allowed to choose a directory, and then
// calls [Load]. Every failure returns an error wrapping ErrRejected.
func SplitPath(path string) (dir, base string, err error) {
	// Only an absolute path is accepted: a relative one would depend on the
	// working directory of the client that starts the server.
	if path == "" || !filepath.IsAbs(path) {
		return "", "", ErrRejected
	}
	// clean is the path with ".", ".." and repeated separators removed.
	clean := filepath.Clean(path)
	dir = filepath.Dir(clean)
	base = strings.TrimPrefix(strings.TrimPrefix(clean, dir), string(filepath.Separator))
	if base == "" || base == "." || base == ".." {
		// The path names a directory such as "/" or ends in "..".
		return "", "", ErrRejected
	}
	return dir, base, nil
}

// Load reads base inside the opened directory dir through the workspace
// reader (the confined reader seam: regular files only, no symbolic link,
// no FIFO, no hard link, at most MaxFileBytes bytes) and parses it. A
// missing file is an error, never a fallback to the default policy.
func Load(dir *mcpfs.Workspace, base string) (*Narrowing, error) {
	if dir == nil {
		return nil, ErrRejected
	}
	data, err := dir.ReadFile(base, MaxFileBytes)
	if err != nil {
		// Missing, refused (symlink, FIFO, directory, hidden name, hard
		// link) or too large: all are the same rejection, and the reason
		// is not kept.
		return nil, ErrRejected
	}
	return Parse(data)
}

// Parse checks the bytes of a policy file and returns its narrowing. It is
// separate from [Load] so that tests can check documents without a file.
func Parse(data []byte) (*Narrowing, error) {
	if int64(len(data)) > MaxFileBytes {
		return nil, ErrRejected
	}
	if err := checkNoDuplicateKeys(data); err != nil {
		return nil, ErrRejected
	}
	// top holds the raw value of each top-level key.
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil || top == nil {
		// Not an object (an array, a string, null, ...), or malformed.
		return nil, ErrRejected
	}
	for k := range top {
		if !contains(TopKeys, k) {
			return nil, ErrRejected
		}
	}
	// "version" is required and must be the number 1.
	rawVersion, ok := top["version"]
	if !ok {
		return nil, ErrRejected
	}
	if v, ok := integer(rawVersion); !ok || v != 1 {
		return nil, ErrRejected
	}
	n := &Narrowing{limits: map[string]int{}}
	if raw, ok := top["tools"]; ok {
		tools, err := parseTools(raw)
		if err != nil {
			return nil, err
		}
		n.tools = tools
	}
	if raw, ok := top["limits"]; ok {
		if err := parseLimits(raw, n.limits); err != nil {
			return nil, err
		}
	}
	if raw, ok := top["roots"]; ok {
		roots, err := parseRoots(raw)
		if err != nil {
			return nil, err
		}
		n.roots, n.rootsSet = roots, true
	}
	return n, nil
}

// contains reports whether list holds s.
func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// integer decodes raw as a JSON integer written without a fraction or an
// exponent ("1", not "1.0" or "1e0"), and reports whether it is one.
func integer(raw json.RawMessage) (int, bool) {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (i != 0 || c != '-') {
			return 0, false
		}
	}
	var v int
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return 0, false
	}
	return v, true
}

// parseTools checks the "tools" value: an array of distinct names, each
// one of the shipped tools. A name the binary does not ship is refused, so
// a file can never add a tool.
func parseTools(raw json.RawMessage) (map[string]bool, error) {
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil || list == nil || isNull(raw) {
		return nil, ErrRejected
	}
	set := map[string]bool{}
	for _, item := range list {
		var name string
		if err := json.Unmarshal(item, &name); err != nil || isNull(item) {
			return nil, ErrRejected
		}
		if !contains(Tools, name) || set[name] {
			return nil, ErrRejected
		}
		set[name] = true
	}
	return set, nil
}

// isNull reports whether raw is the JSON literal null.
func isNull(raw json.RawMessage) bool {
	return strings.TrimSpace(string(raw)) == "null"
}

// parseLimits checks the "limits" value: an object whose keys are limit
// names and whose values are integers between the rule's Min and Max. A
// value above Max would widen the default and is refused.
func parseLimits(raw json.RawMessage, into map[string]int) error {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil || isNull(raw) {
		return ErrRejected
	}
	for k, v := range obj {
		found := false
		for _, rule := range LimitRules {
			if rule.Name != k {
				continue
			}
			found = true
			n, ok := integer(v)
			if !ok || n < rule.Min || n > rule.Max {
				return ErrRejected
			}
			into[k] = n
		}
		if !found {
			return ErrRejected
		}
	}
	return nil
}

// parseRoots checks the "roots" value: an array of distinct
// workspace-relative directory paths in the path grammar of internal/mcpfs
// (design note section 8 item 3). The grammar already refuses absolute
// paths, "..", empty segments, hidden names and backslashes, so a root can
// only name a place inside the workspace.
func parseRoots(raw json.RawMessage) ([]string, error) {
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil || list == nil || isNull(raw) {
		return nil, ErrRejected
	}
	roots := []string{}
	for _, item := range list {
		var r string
		if err := json.Unmarshal(item, &r); err != nil || isNull(item) {
			return nil, ErrRejected
		}
		if mcpfs.CheckPath(r) != nil || contains(roots, r) {
			return nil, ErrRejected
		}
		roots = append(roots, r)
	}
	return roots, nil
}

// checkNoDuplicateKeys walks the JSON document token by token and fails on
// a repeated key in any object, on malformed JSON, and on anything after
// the first value (a second document).
func checkNoDuplicateKeys(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	// scopes is the stack of open objects and arrays; for an object, seen
	// holds the keys met so far and wantKey says the next string is a key.
	type scope struct {
		object  bool
		seen    map[string]bool
		wantKey bool
	}
	var scopes []*scope
	// valueDone marks that a value ended in the enclosing object, so the
	// next string there is a key again. A value that ends with no open
	// scope is a complete top-level value, counted in topDone.
	topDone := 0
	valueDone := func() {
		if len(scopes) > 0 {
			if s := scopes[len(scopes)-1]; s.object {
				s.wantKey = true
			}
			return
		}
		topDone++
	}
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return ErrRejected
		}
		// Exactly one document: a token after a complete top-level value
		// starts a second value (a second document) or is trailing data.
		// (Before this check the loop read on, and a second document was
		// refused only later, by json.Unmarshal in Parse.)
		if len(scopes) == 0 && topDone > 0 {
			return ErrRejected
		}
		if d, ok := tok.(json.Delim); ok {
			switch d {
			case '{':
				scopes = append(scopes, &scope{object: true, seen: map[string]bool{}, wantKey: true})
			case '[':
				scopes = append(scopes, &scope{})
			case '}', ']':
				scopes = scopes[:len(scopes)-1]
				valueDone()
			}
			continue
		}
		if len(scopes) > 0 {
			if s := scopes[len(scopes)-1]; s.object && s.wantKey {
				key, ok := tok.(string)
				if !ok {
					return ErrRejected
				}
				if s.seen[key] {
					return ErrRejected
				}
				s.seen[key] = true
				s.wantKey = false
				continue
			}
		}
		valueDone()
	}
	if len(scopes) != 0 {
		return ErrRejected
	}
	// The loop above stops only at the end of the input, so the decoder
	// is at the end here; a second document was refused inside the loop.
	return nil
}
