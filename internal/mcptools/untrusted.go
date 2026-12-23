// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcptools

import (
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// The values of the src struct tag that every result field carries
// (design note section 3.1, independent security review L-5).
const (
	// SrcFile marks a field derived from file content. Its JSON pointer
	// (or the pointer of an enclosing object or list) must appear in the
	// result's untrusted list.
	SrcFile = "file"
	// SrcFixed marks a field filled only from catalog text, a fixed
	// vocabulary or embedded repository data.
	SrcFixed = "fixed"
	// SrcCaller marks a field derived from the caller's arguments. The
	// tool may list it under untrusted as well (the scaffold name is).
	SrcCaller = "caller"
)

// ErrSources is wrapped by every failure of [CheckSources].
var ErrSources = errors.New("mcptools: result field source rule violated")

// CheckSources enforces the normative untrusted rule on result, a struct
// or a pointer to one: every exported field must carry a json name and a
// src tag of file, fixed or caller; nested structs and lists of structs
// are walked; and every file field present in the JSON (an omitempty
// field with its zero value is absent) must be covered by an entry of
// untrusted, which covers its own pointer and everything below it.
//
// Pointers follow RFC 6901 with list indexes, for example
// "/failures/3/party"; "/failures" covers every element. The error names
// the offending field path and wraps [ErrSources].
func CheckSources(result any, untrusted []string) error {
	v := reflect.ValueOf(result)
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return errors.Join(ErrSources, errors.New("nil result"))
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return errors.Join(ErrSources, errors.New("result is not a struct"))
	}
	return walkSources(v, "", untrusted)
}

// walkSources checks the fields of the struct value v whose JSON pointer
// is prefix.
func walkSources(v reflect.Value, prefix string, untrusted []string) error {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name, omitEmpty := jsonName(f)
		if name == "" {
			return errors.Join(ErrSources, errors.New(t.Name()+"."+f.Name+": no json name"))
		}
		src := f.Tag.Get("src")
		if src != SrcFile && src != SrcFixed && src != SrcCaller {
			return errors.Join(ErrSources, errors.New(t.Name()+"."+f.Name+": src tag missing or invalid"))
		}
		fv := v.Field(i)
		if omitEmpty && fv.IsZero() {
			continue
		}
		ptr := prefix + "/" + escapePointer(name)
		if src == SrcFile && !covered(ptr, untrusted) {
			return errors.Join(ErrSources, errors.New(t.Name()+"."+f.Name+": file field "+ptr+" not listed in untrusted"))
		}
		if err := walkValue(fv, ptr, untrusted); err != nil {
			return err
		}
	}
	return nil
}

// walkValue descends into structs, pointers to structs and lists of them.
func walkValue(v reflect.Value, ptr string, untrusted []string) error {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return nil
		}
		return walkValue(v.Elem(), ptr, untrusted)
	case reflect.Struct:
		return walkSources(v, ptr, untrusted)
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			if err := walkValue(v.Index(i), ptr+"/"+strconv.Itoa(i), untrusted); err != nil {
				return err
			}
		}
	}
	return nil
}

// jsonName returns the JSON object key of f and whether it has
// omitempty. A field tagged json:"-" or without a json tag has no name.
func jsonName(f reflect.StructField) (string, bool) {
	tag, ok := f.Tag.Lookup("json")
	if !ok || tag == "-" {
		return "", false
	}
	parts := strings.Split(tag, ",")
	return parts[0], slices.Contains(parts[1:], "omitempty")
}

// escapePointer escapes one reference token of a JSON pointer (RFC 6901
// section 3: "~" becomes "~0", "/" becomes "~1").
func escapePointer(s string) string {
	return strings.NewReplacer("~", "~0", "/", "~1").Replace(s)
}

// covered reports whether ptr equals an entry of untrusted or lies below
// one.
func covered(ptr string, untrusted []string) bool {
	for _, u := range untrusted {
		if ptr == u || strings.HasPrefix(ptr, u+"/") {
			return true
		}
	}
	return false
}
