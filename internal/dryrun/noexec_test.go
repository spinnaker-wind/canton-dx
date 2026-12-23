// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package dryrun

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/prepared"
)

// renameParty returns a deep copy of t with party id from replaced by to.
func renameParty(t *prepared.Tree, from, to string) *prepared.Tree {
	sw := func(xs []string) []string {
		out := make([]string, len(xs))
		for i, x := range xs {
			if x == from {
				x = to
			}
			out[i] = x
		}
		return out
	}
	var cp func(n *prepared.Node) *prepared.Node
	cp = func(n *prepared.Node) *prepared.Node {
		c := *n
		c.Signatories, c.Stakeholders, c.ActingParties, c.ChoiceObservers, c.KeyMaintainers = sw(n.Signatories), sw(n.Stakeholders), sw(n.ActingParties), sw(n.ChoiceObservers), sw(n.KeyMaintainers)
		c.Children = nil
		for _, ch := range n.Children {
			c.Children = append(c.Children, cp(ch))
		}
		return &c
	}
	out := *t
	out.ActAs = sw(t.ActAs)
	out.Roots = nil
	for _, r := range t.Roots {
		out.Roots = append(out.Roots, cp(r))
	}
	return &out
}

// executeNames are spellings of the execute / submit-prepared path. None
// may appear in a non-test source file of the dry-run code.
var executeNames = regexp.MustCompile(`(?i)interactive-submission/execute|executesubmission|execute_submission|submit-prepared|executeandwait|SubmitAndWait\(`)

// TestNoExecutePath greps every non-test Go file of internal/dryrun and
// cmd/cdx/dryruncmd*.go for the execute path (M3 plan acceptance "no
// execute path in code"). SubmitAndWait( is matched too: the dry-run
// code itself never commits; only the scenario runner, which it wraps
// for the setup steps, does (intercept.go delegates through the
// runner.Ledger interface, named without a call here).
func TestNoExecutePath(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	more, _ := filepath.Glob(filepath.Join("..", "..", "cmd", "cdx", "dryruncmd*.go"))
	files = append(files, more...)
	n := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		n++
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if executeNames.MatchString(line) && !strings.Contains(line, "i.real.SubmitAndWait(ctx, req)") && !strings.HasPrefix(line, "func (i *Interceptor) SubmitAndWait(") {
				t.Errorf("%s:%d names an execute or commit path: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
	if n < 7 {
		t.Fatalf("scanned only %d files; the glob is wrong", n)
	}
}
