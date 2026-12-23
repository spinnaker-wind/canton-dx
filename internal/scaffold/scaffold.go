// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

// Package scaffold builds the files of a new Daml project for "cdx new"
// (M3 slice S1, SPEC section 7 row "cdx new", independent security review finding M-3).
//
// # Role in the architecture
//
// The command layer (cmd/cdx/newcmd.go) parses flags and calls [Create].
// This package owns the three things that decide what is written:
//
//   - the project-name policy ([ValidateName]), an allowlist that is
//     stricter than both a file name and a Daml package name;
//   - the templates, embedded in the binary with go:embed from
//     templates/<template>/ (never read from the working directory, a
//     user directory or the network);
//   - rendering ([Render]): a closed set of placeholder tokens is
//     replaced by plain string replacement (strings.ReplaceAll). There is
//     no template engine: no text/template, no html/template, no
//     conditionals, loops, environment or file interpolation.
//
// Writing is delegated to [safeio.CreateTree], the create-only
// primitive: it makes the project directory with Mkdir, every file with
// O_EXCL, and on failure removes only what it created.
//
// This package spawns no process and never runs git (an import-guard
// test refuses os/exec and the template packages).
//
// # Template layout
//
// Every embedded file ends in ".tmpl", so no tool scanning this
// repository (dpm, YAML or Daml tooling) mistakes a template for a real
// project file. Rendering strips the suffix, and a base name of
// "gitignore" becomes ".gitignore" (go:embed would otherwise need the
// all: prefix to include a dot file).
package scaffold

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/version"
)

// templateFS holds the embedded templates, one directory per template
// name under templates/.
//
//go:embed templates
var templateFS embed.FS

// Templates lists the template names "cdx new --template" accepts, in
// the order help text shows them. DefaultTemplate is the one used when
// --template is not given.
var Templates = []string{"basic", "multi-party"}

// DefaultTemplate is the template "cdx new" uses without --template.
const DefaultTemplate = "basic"

// The placeholders are the only tokens Render replaces. Each is spelled
// so it cannot occur by accident in Daml, YAML or Markdown.
const (
	// PlaceholderName becomes the validated project name. It is the Daml
	// package name, the scenario name and part of the DAR path.
	PlaceholderName = "__CDX_PROJECT_NAME__"
	// PlaceholderSDK becomes version.PinnedSDK, the Daml SDK pin, which a
	// test keeps equal to SDK_VERSION in tooling/versions.env.
	PlaceholderSDK = "__CDX_SDK_VERSION__"
	// PlaceholderTemplate becomes the template name, for example "basic".
	PlaceholderTemplate = "__CDX_TEMPLATE__"
)

// placeholderPattern matches anything shaped like a placeholder. Render
// refuses output that still matches it, so an unknown or misspelled
// token can never reach a generated file.
var placeholderPattern = regexp.MustCompile(`__CDX_[A-Z0-9_]*__`)

// MaxNameLen is the longest accepted project name, in bytes (all
// accepted characters are ASCII, so bytes equal characters).
const MaxNameLen = 64

// namePattern is the name allowlist: lowercase ASCII letters and digits
// in hyphen-separated components, each component starting with a
// letter. It is a subset of the plan's ^[a-z][a-z0-9-]{0,63}$ that also
// refuses a trailing hyphen, a double hyphen and a component that starts
// with a digit, so every accepted name is also a valid Daml package
// name and a portable directory name.
var namePattern = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z][a-z0-9]*)*$`)

// reservedNames are refused even though they match namePattern: Windows
// device names (a directory with such a name is unusable there) and the
// names of the Daml packages every generated project depends on.
var reservedNames = []string{
	"con", "prn", "aux", "nul",
	"com1", "com2", "com3", "com4", "com5", "com6", "com7", "com8", "com9",
	"lpt1", "lpt2", "lpt3", "lpt4", "lpt5", "lpt6", "lpt7", "lpt8", "lpt9",
	"daml", "daml-prim", "daml-stdlib", "daml-script",
}

// ErrInvalidName is returned (wrapped) by ValidateName, Render and
// Create for a project name the policy refuses.
var ErrInvalidName = errors.New("scaffold: invalid project name")

// ErrUnknownTemplate is returned (wrapped) for a template name that is
// not in [Templates].
var ErrUnknownTemplate = errors.New("scaffold: unknown template")

// ErrRender is returned (wrapped) when an embedded template is broken,
// for example a placeholder left over after substitution. It is an
// internal error, never the user's fault.
var ErrRender = errors.New("scaffold: template render failed")

// ValidateName reports why name cannot be a project name, or nil.
//
// name is the project name as typed. Accepted: 1 to [MaxNameLen]
// characters matching namePattern and not in reservedNames. Everything
// else is refused, including the empty name, ".", "..", any slash or
// backslash, spaces, a leading "-", uppercase, underscore, dot, NUL and
// other control characters, and any non-ASCII character.
//
// The error wraps [ErrInvalidName]; its text gives the rule that was
// broken and never repeats the name.
func ValidateName(name string) error {
	switch {
	case name == "":
		return fmt.Errorf("%w: the name is empty", ErrInvalidName)
	case len(name) > MaxNameLen:
		return fmt.Errorf("%w: the name is longer than %d characters", ErrInvalidName, MaxNameLen)
	case !namePattern.MatchString(name):
		return fmt.Errorf("%w: use lowercase letters, digits and single hyphens; start with a letter and start every part after a hyphen with a letter", ErrInvalidName)
	case slices.Contains(reservedNames, name):
		return fmt.Errorf("%w: the name is reserved", ErrInvalidName)
	}
	return nil
}

// checkTemplate wraps ErrUnknownTemplate when tmpl is not in Templates.
func checkTemplate(tmpl string) error {
	if !slices.Contains(Templates, tmpl) {
		return ErrUnknownTemplate
	}
	return nil
}

// Render returns the files of a new project named name from template
// tmpl, sorted by path. Nothing is written.
//
// tmpl must be one of [Templates]; name must pass [ValidateName].
//
// The error wraps [ErrUnknownTemplate], [ErrInvalidName], or
// [ErrRender] (a broken embedded template: an unreadable file, an
// unknown or leftover placeholder).
func Render(tmpl, name string) ([]safeio.TreeFile, error) {
	if err := checkTemplate(tmpl); err != nil {
		return nil, err
	}
	if err := ValidateName(name); err != nil {
		return nil, err
	}
	// replacer is the closed placeholder set, applied in one pass.
	replacer := strings.NewReplacer(
		PlaceholderName, name,
		PlaceholderSDK, version.PinnedSDK,
		PlaceholderTemplate, tmpl,
	)
	base := "templates/" + tmpl
	var out []safeio.TreeFile
	err := fs.WalkDir(templateFS, base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, ok := strings.CutSuffix(strings.TrimPrefix(p, base+"/"), ".tmpl")
		if !ok {
			return fmt.Errorf("%s does not end in .tmpl", p)
		}
		if path.Base(rel) == "gitignore" {
			rel = path.Join(path.Dir(rel), ".gitignore")
		}
		raw, err := templateFS.ReadFile(p)
		if err != nil {
			return err
		}
		text := replacer.Replace(string(raw))
		if placeholderPattern.MatchString(text) {
			return fmt.Errorf("%s keeps an unknown or unreplaced placeholder", p)
		}
		out = append(out, safeio.TreeFile{Path: rel, Data: []byte(text)})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRender, err)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: template %s has no files", ErrRender, tmpl)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// Create renders template tmpl for name and writes it as the new
// directory name inside parentDir with [safeio.CreateTree].
//
// parentDir is the trusted directory that receives the project, for
// example "." (the working directory).
//
// The result is the list of written files (slash paths relative to the
// new directory, sorted) on success. The error wraps the errors of
// [Render], or the errors of [safeio.CreateTree] (notably
// [safeio.ErrExists] when the name is taken); on error nothing that
// existed before the call has changed.
func Create(parentDir, tmpl, name string) ([]string, error) {
	files, err := Render(tmpl, name)
	if err != nil {
		return nil, err
	}
	if err := safeio.CreateTree(parentDir, name, files); err != nil {
		return nil, err
	}
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.Path
	}
	return paths, nil
}
