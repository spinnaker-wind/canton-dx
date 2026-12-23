// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package prepublish

// Read-only git access and the out-of-repository output guard.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// runGit runs "git <args>" inside dir and returns its standard output.
// Optional locks are disabled so that even read commands such as "git status"
// never refresh the index on disk. On failure the error names the git
// subcommand but not git's standard error, which could echo file content.
func runGit(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		sub := ""
		if len(args) > 0 {
			sub = args[0]
		}
		return nil, fmt.Errorf("git %s failed: %w", sub, err)
	}
	return out.Bytes(), nil
}

// repoRoot returns the absolute, symlink-resolved top-level directory of the
// work tree that contains dir.
func repoRoot(dir string) (string, error) {
	out, err := runGit(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("not inside a git work tree: %w", err)
	}
	top := strings.TrimSpace(string(out))
	if top == "" {
		return "", errors.New("git rev-parse --show-toplevel returned nothing (bare repository?)")
	}
	real, err := filepath.EvalSymlinks(top)
	if err != nil {
		return "", fmt.Errorf("resolve repository root: %w", err)
	}
	return filepath.Clean(real), nil
}

// resolveExisting resolves p to an absolute, symlink-free path even when p
// does not exist yet: the deepest existing ancestor is resolved with
// filepath.EvalSymlinks and the not-yet-existing suffix is appended. This
// catches an output directory that does not exist but whose parent is a
// symlink into the repository.
func resolveExisting(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	cur := filepath.Clean(abs)
	var suffix []string
	for {
		_, err := os.Lstat(cur)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		suffix = append([]string{filepath.Base(cur)}, suffix...)
		cur = parent
	}
	real, err := filepath.EvalSymlinks(cur)
	if err != nil {
		return "", err
	}
	parts := append([]string{real}, suffix...)
	return filepath.Clean(filepath.Join(parts...)), nil
}

// inside reports whether path is root itself or lies below root. Both paths
// must already be absolute and clean.
func inside(root, path string) bool {
	if path == root {
		return true
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// ErrOutInsideRepo is returned when the output directory resolves inside the
// repository under audit (directly, through "..", or through a symlink).
var ErrOutInsideRepo = errors.New("output directory must be outside the repository root")

// checkOutDir validates the --out directory. root is the resolved repository
// root. It returns the resolved output path, or an error when out is empty
// or resolves inside the repository.
func checkOutDir(root, out string) (string, error) {
	if strings.TrimSpace(out) == "" {
		return "", errors.New("--out is required: name an output directory outside the repository")
	}
	resolved, err := resolveExisting(out)
	if err != nil {
		return "", fmt.Errorf("resolve --out: %w", err)
	}
	if inside(root, resolved) {
		return "", ErrOutInsideRepo
	}
	// A linked work tree keeps its git directory elsewhere; refuse that too,
	// because writing there would modify repository metadata.
	if gd, err := runGit(root, "rev-parse", "--git-common-dir"); err == nil {
		g := strings.TrimSpace(string(gd))
		if g != "" {
			if !filepath.IsAbs(g) {
				g = filepath.Join(root, g)
			}
			if rg, err := filepath.EvalSymlinks(g); err == nil && inside(filepath.Clean(rg), resolved) {
				return "", ErrOutInsideRepo
			}
		}
	}
	return resolved, nil
}

// splitZ splits NUL-separated git output and drops a trailing empty element.
func splitZ(b []byte) []string {
	var out []string
	for _, part := range bytes.Split(b, []byte{0}) {
		if len(part) > 0 {
			out = append(out, string(part))
		}
	}
	return out
}
