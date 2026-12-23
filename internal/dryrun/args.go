// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package dryrun

// args.go: the --args value of an ad-hoc dry-run. It is untrusted JSON
// typed by the user or read from a file the user names, so it is parsed
// strictly and bounded before anything is built from it.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

const (
	// MaxArgsBytes caps the argument JSON, inline or from a file. Unit:
	// bytes. The scenario loader's whole-file cap is 256 KiB
	// (scenario.MaxScenarioBytes); one command's arguments get the same.
	MaxArgsBytes = 256 << 10
	// MaxArgsDepth caps JSON nesting (objects and arrays), the same limit
	// the scenario YAML pre-pass uses (internal/scenario maxYAMLDepth).
	MaxArgsDepth = 64
)

// ErrInput is wrapped by every error caused by the user's own input
// (flags, argument JSON, grammar). The command maps it to exit 4, and it
// is always detected before the sandbox boots.
var ErrInput = errors.New("dry-run: invalid input")

// inputErr wraps ErrInput with a message. The message must already be
// safe to print (fixed text, or values passed through sanitize).
func inputErr(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInput, fmt.Sprintf(format, a...))
}

// ReadFileFunc is the confined read used for "@file" values; production
// passes safeio.ReadFile. root is the directory the path is confined
// under, rel the user's path, max the byte cap.
type ReadFileFunc func(root, rel string, max int64) ([]byte, error)

// LoadArgs turns the --args flag value into a parsed JSON object.
//
// value is the flag text. If it starts with "@", the rest is a path
// relative to root, read through read (safeio.ReadFile in production:
// relative only, no "..", no symlink escape, regular files only, at most
// MaxArgsBytes). Any other value is the JSON text itself. An empty
// value means "{}" (a template or choice with no fields).
//
// The result is a map from ParseArgs. Every error wraps ErrInput, except
// a file that exists but cannot be read for an environment reason (an
// I/O error other than a refusal, a too-large file or a missing file),
// which is returned unwrapped so the caller can map it to exit 2.
func LoadArgs(value, root string, read ReadFileFunc) (map[string]any, error) {
	if value == "" {
		return map[string]any{}, nil
	}
	data := []byte(value)
	if rel, ok := strings.CutPrefix(value, "@"); ok {
		if read == nil {
			read = safeio.ReadFile
		}
		b, err := read(root, rel, MaxArgsBytes)
		switch {
		case errors.Is(err, safeio.ErrRefused), errors.Is(err, safeio.ErrTooLarge), errors.Is(err, io.ErrUnexpectedEOF):
			return nil, inputErr("--args file %q is refused: %s", safeio.DisplayPath(rel), sanitize.String(err.Error()))
		case err != nil && strings.Contains(err.Error(), "no such file"):
			return nil, inputErr("--args file %q does not exist", safeio.DisplayPath(rel))
		case err != nil:
			return nil, fmt.Errorf("could not read --args file %q: %s", safeio.DisplayPath(rel), sanitize.String(err.Error()))
		}
		data = b
	}
	return ParseArgs(data)
}

// ParseArgs parses argument JSON strictly: at most MaxArgsBytes, valid
// UTF-8, exactly one JSON value which must be an object, no duplicate
// key in any object, nesting at most MaxArgsDepth, nothing after the
// value but white space. Numbers are kept as json.Number (their exact
// text), because Daml Decimal and Int64 values must not pass through a
// float64. Every error wraps ErrInput and quotes no user text.
func ParseArgs(data []byte) (map[string]any, error) {
	if len(data) > MaxArgsBytes {
		return nil, inputErr("--args is larger than %d bytes", MaxArgsBytes)
	}
	if !utf8.Valid(data) {
		return nil, inputErr("--args is not valid UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := strictValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, inputErr("--args must hold exactly one JSON value")
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, inputErr("--args must be a JSON object")
	}
	return obj, nil
}

// strictValue reads one JSON value from dec token by token, refusing
// duplicate keys and nesting deeper than MaxArgsDepth. depth is the
// number of enclosing objects and arrays.
func strictValue(dec *json.Decoder, depth int) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, inputErr("--args is not valid JSON")
	}
	switch t := tok.(type) {
	case json.Delim:
		if depth+1 > MaxArgsDepth {
			return nil, inputErr("--args nests deeper than %d levels", MaxArgsDepth)
		}
		switch t {
		case '{':
			obj := map[string]any{}
			for dec.More() {
				kt, err := dec.Token()
				key, ok := kt.(string)
				if err != nil || !ok {
					return nil, inputErr("--args is not valid JSON")
				}
				if _, dup := obj[key]; dup {
					return nil, inputErr("--args repeats the key %q in one object", sanitize.String(key))
				}
				val, err := strictValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				obj[key] = val
			}
			if _, err := dec.Token(); err != nil {
				return nil, inputErr("--args is not valid JSON")
			}
			return obj, nil
		case '[':
			arr := []any{}
			for dec.More() {
				val, err := strictValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				arr = append(arr, val)
			}
			if _, err := dec.Token(); err != nil {
				return nil, inputErr("--args is not valid JSON")
			}
			return arr, nil
		}
		return nil, inputErr("--args is not valid JSON")
	default:
		return t, nil
	}
}

// PartyTokens returns, in first-seen order, the symbolic party names the
// value refers to: every string that is exactly "$Name" with a valid
// party name. A string that starts with "$" but is not a valid "$Name"
// is an input error (a typo must not silently become literal text).
func PartyTokens(v any) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	var walk func(v any) error
	walk = func(v any) error {
		switch t := v.(type) {
		case string:
			if name, ok := strings.CutPrefix(t, "$"); ok {
				if !ValidPartyName(name) {
					return inputErr("--args value %q starts with \"$\" but is not a $PartyName token", sanitize.String(t))
				}
				if !seen[name] {
					seen[name] = true
					out = append(out, name)
				}
			}
		case map[string]any:
			for _, k := range sortedKeys(t) {
				if err := walk(t[k]); err != nil {
					return err
				}
			}
		case []any:
			for _, e := range t {
				if err := walk(e); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return out, walk(v)
}

// SubstituteParties returns a deep copy of v with every "$Name" string
// replaced by ids[Name], the ledger party id the sandbox allocated. A
// name missing from ids is an error (PartyTokens should have been
// checked against the declared parties first). v is not changed.
func SubstituteParties(v any, ids map[string]string) (any, error) {
	switch t := v.(type) {
	case string:
		if name, ok := strings.CutPrefix(t, "$"); ok {
			id, ok := ids[name]
			if !ok {
				return nil, inputErr("--args names party %q, which is not declared with --act-as or --party", sanitize.String(name))
			}
			return id, nil
		}
		return t, nil
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			s, err := SubstituteParties(e, ids)
			if err != nil {
				return nil, err
			}
			out[k] = s
		}
		return out, nil
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			s, err := SubstituteParties(e, ids)
			if err != nil {
				return nil, err
			}
			out[i] = s
		}
		return out, nil
	}
	return v, nil
}
