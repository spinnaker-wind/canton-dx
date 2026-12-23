// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package sanitize

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
)

// ErrCollision is returned when two map keys become the same string
// after sanitizing. The CLI maps this to exit 4.
var ErrCollision = errors.New("sanitize: map keys collide after sanitizing")

// ErrValue is returned when a value cannot be sanitized (for example
// it is not JSON-encodable). The CLI maps this to exit 4.
var ErrValue = errors.New("sanitize: cannot sanitize value")

// ErrTooLarge is returned when a value exceeds MaxValueBytes or
// MaxValueNodes. The CLI maps this to exit 4.
var ErrTooLarge = errors.New("sanitize: input too large")

// ErrDuplicateKey is returned when json.RawMessage, or JSON produced
// by a typed value's marshaler, contains a literal duplicate object
// key at any nesting depth. The CLI maps this to exit 4.
var ErrDuplicateKey = errors.New("sanitize: duplicate JSON key")

// MaxValueBytes is the cap on a value's serialized size or accumulated
// string bytes (8 MiB), matching the report write cap.
const MaxValueBytes = 8 << 20

// MaxValueNodes is the cap on nodes visited while walking or decoding
// a value, matching the report tree cap.
const MaxValueNodes = 100000

// MapKey sanitizes k and records the result in seen. If the sanitized
// key is already present, it returns ErrCollision.
func MapKey(seen map[string]struct{}, k string) (string, error) {
	nk := String(k)
	if _, ok := seen[nk]; ok {
		return "", fmt.Errorf("%w: %q", ErrCollision, nk)
	}
	seen[nk] = struct{}{}
	return nk, nil
}

// Value sanitizes v for report output. JSON-generic types (string,
// []any, map[string]any, numbers, bool and nil) and the common typed
// containers []string and map[string]string are walked in place, with
// a running node and byte budget. Any other type is size-checked,
// then round-tripped through encoding/json into any and walked, so
// structs cannot carry unsanitized text. The JSON decode uses
// UseNumber so integers above 2^53 keep exact precision, and literal
// duplicate keys are rejected. Map-key collisions after sanitizing
// return ErrCollision. Values that cannot be encoded return ErrValue.
// Values that exceed MaxValueBytes or MaxValueNodes return ErrTooLarge.
func Value(v any) (any, error) {
	return value(v, &budget{})
}

type budget struct {
	nodes int
	bytes int
}

func (b *budget) add(nodes, nbytes int) error {
	b.nodes += nodes
	b.bytes += nbytes
	if b.nodes > MaxValueNodes || b.bytes > MaxValueBytes {
		return fmt.Errorf("%w: %d nodes, %d bytes (max %d nodes, %d bytes)",
			ErrTooLarge, b.nodes, b.bytes, MaxValueNodes, MaxValueBytes)
	}
	return nil
}

// checkContainer counts the container as one node and rejects early if
// n children alone would exceed the node cap. Children are then counted
// as they are visited, so they are not double-counted here.
func (b *budget) checkContainer(n int) error {
	if b.nodes+1+n > MaxValueNodes {
		return fmt.Errorf("%w: %d nodes (max %d)", ErrTooLarge, b.nodes+1+n, MaxValueNodes)
	}
	return b.add(1, 0)
}

func value(v any, b *budget) (any, error) {
	switch x := v.(type) {
	case nil:
		if err := b.add(1, 0); err != nil {
			return nil, err
		}
		return nil, nil
	case string:
		if err := b.add(1, len(x)); err != nil {
			return nil, err
		}
		return String(x), nil
	case bool, float64, json.Number:
		if err := b.add(1, 0); err != nil {
			return nil, err
		}
		return x, nil
	case int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64, float32:
		if err := b.add(1, 0); err != nil {
			return nil, err
		}
		return x, nil
	case []any:
		if err := b.checkContainer(len(x)); err != nil {
			return nil, err
		}
		out := make([]any, len(x))
		for i, e := range x {
			s, err := value(e, b)
			if err != nil {
				return nil, err
			}
			out[i] = s
		}
		return out, nil
	case []string:
		if err := b.checkContainer(len(x)); err != nil {
			return nil, err
		}
		out := make([]any, len(x))
		for i, s := range x {
			if err := b.add(1, len(s)); err != nil {
				return nil, err
			}
			out[i] = String(s)
		}
		return out, nil
	case map[string]any:
		if err := b.checkContainer(len(x)); err != nil {
			return nil, err
		}
		out := make(map[string]any, len(x))
		seen := make(map[string]struct{}, len(x))
		for k, val := range x {
			if err := b.add(0, len(k)); err != nil {
				return nil, err
			}
			nk, err := MapKey(seen, k)
			if err != nil {
				return nil, err
			}
			sv, err := value(val, b)
			if err != nil {
				return nil, err
			}
			out[nk] = sv
		}
		return out, nil
	case map[string]string:
		if err := b.checkContainer(len(x)); err != nil {
			return nil, err
		}
		out := make(map[string]any, len(x))
		seen := make(map[string]struct{}, len(x))
		for k, val := range x {
			if err := b.add(1, len(k)+len(val)); err != nil {
				return nil, err
			}
			nk, err := MapKey(seen, k)
			if err != nil {
				return nil, err
			}
			out[nk] = String(val)
		}
		return out, nil
	case json.RawMessage:
		return valueFromJSON(x)
	default:
		if err := boundValue(x, b); err != nil {
			return nil, err
		}
		raw, err := json.Marshal(x)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrValue, err)
		}
		if len(raw) > MaxValueBytes {
			return nil, fmt.Errorf("%w: %d bytes (max %d)", ErrTooLarge, len(raw), MaxValueBytes)
		}
		return valueFromJSON(raw)
	}
}

func valueFromJSON(raw []byte) (any, error) {
	if len(raw) > MaxValueBytes {
		return nil, fmt.Errorf("%w: %d bytes (max %d)", ErrTooLarge, len(raw), MaxValueBytes)
	}
	inner, err := decodeJSON(raw)
	if err != nil {
		return nil, err
	}
	return value(inner, &budget{})
}

// decodeJSON decodes a JSON document with UseNumber and rejects
// literal duplicate keys at any depth. The result is unsanitized;
// the caller walks it with value.
func decodeJSON(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	v, err := readJSON(dec, &budget{})
	if err != nil {
		if errors.Is(err, ErrTooLarge) || errors.Is(err, ErrDuplicateKey) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", ErrValue, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("%w: trailing data", ErrValue)
		}
		return nil, fmt.Errorf("%w: %v", ErrValue, err)
	}
	return v, nil
}

func readJSON(dec *json.Decoder, b *budget) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			m := map[string]any{}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, ok := kt.(string)
				if !ok {
					return nil, fmt.Errorf("expected object key, got %T", kt)
				}
				if err := b.add(1, len(key)); err != nil {
					return nil, err
				}
				if _, exists := m[key]; exists {
					return nil, fmt.Errorf("%w: %q", ErrDuplicateKey, key)
				}
				val, err := readJSON(dec, b)
				if err != nil {
					return nil, err
				}
				m[key] = val
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			if err := b.add(1, 0); err != nil {
				return nil, err
			}
			return m, nil
		case '[':
			var arr []any
			for dec.More() {
				if err := b.add(1, 0); err != nil {
					return nil, err
				}
				val, err := readJSON(dec, b)
				if err != nil {
					return nil, err
				}
				arr = append(arr, val)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			if err := b.add(1, 0); err != nil {
				return nil, err
			}
			return arr, nil
		default:
			return nil, fmt.Errorf("unexpected delimiter %v", t)
		}
	case string:
		if err := b.add(1, len(t)); err != nil {
			return nil, err
		}
		return t, nil
	case json.Number, bool, float64, nil:
		if err := b.add(1, 0); err != nil {
			return nil, err
		}
		return t, nil
	default:
		return nil, fmt.Errorf("unexpected token %T", t)
	}
}

// boundValue is a cheap pre-marshal walk of a typed value. It counts
// container lengths first so a 2M-item slice is rejected without
// building a serialized copy. Pointer identity is tracked only on the
// current recursion path: cycles are skipped, but a shared pointer is
// counted at every appearance, matching json.Marshal's expansion.
func boundValue(v any, b *budget) error {
	return boundReflect(reflect.ValueOf(v), b, map[uintptr]struct{}{})
}

func boundReflect(rv reflect.Value, b *budget, path map[uintptr]struct{}) error {
	var entered []uintptr
	defer func() {
		for _, p := range entered {
			delete(path, p)
		}
	}()
	for rv.Kind() == reflect.Interface || rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return b.add(1, 0)
		}
		if rv.Kind() == reflect.Pointer {
			ptr := rv.Pointer()
			if _, ok := path[ptr]; ok {
				return nil // cycle on the current path
			}
			path[ptr] = struct{}{}
			entered = append(entered, ptr)
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.Invalid:
		return b.add(1, 0)
	case reflect.String:
		return b.add(1, rv.Len())
	case reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Uintptr, reflect.Float32, reflect.Float64:
		return b.add(1, 0)
	case reflect.Slice, reflect.Array:
		n := rv.Len()
		if rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() == reflect.Uint8 {
			return b.add(1, n)
		}
		if err := b.checkContainer(n); err != nil {
			return err
		}
		if rv.Kind() == reflect.Slice && rv.IsNil() {
			return nil
		}
		for i := 0; i < n; i++ {
			if err := boundReflect(rv.Index(i), b, path); err != nil {
				return err
			}
		}
		return nil
	case reflect.Map:
		if rv.IsNil() {
			return b.add(1, 0)
		}
		n := rv.Len()
		if err := b.checkContainer(n); err != nil {
			return err
		}
		iter := rv.MapRange()
		for iter.Next() {
			if err := boundReflect(iter.Key(), b, path); err != nil {
				return err
			}
			if err := boundReflect(iter.Value(), b, path); err != nil {
				return err
			}
		}
		return nil
	case reflect.Struct:
		if err := b.add(1, 0); err != nil {
			return err
		}
		t := rv.Type()
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if f.PkgPath != "" || f.Tag.Get("json") == "-" {
				continue
			}
			if err := boundReflect(rv.Field(i), b, path); err != nil {
				return err
			}
		}
		return nil
	default:
		// chan, func, etc. leave the error to json.Marshal
		return nil
	}
}
