// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package mcpserver

// Guard G1, the import-closure guard of design note section 13, with the
// extra passes of independent security review leftover R3-1. For each of the five targets it
// lists the guarded packages and every dependency, with cgo off and, in a
// second list-only pass, with cgo on, and checks:
//
//   - hard bans anywhere in the closure: os/exec, plugin, runtime/cgo,
//     golang.org/x/tools/...; golang.org/x/sys/... imported by any package
//     other than internal/confine (or x/sys itself); a non-standard
//     package with cgo files (the cgo-on pass makes this check real: with
//     cgo off, cgo files move to IgnoredGoFiles). Since slice S5a three
//     bans have a reviewed, pinned exception, because the official MCP Go
//     SDK (intake: independent security review report intake-mcp-go-sdk-v1.9.1-2026-12-14)
//     links them: os/exec may be imported only by the SDK package
//     github.com/modelcontextprotocol/go-sdk/mcp (its client-side
//     CommandTransport; the compensating controls are guard G3 and the
//     probe-binary check G5 of slice S5b and the kernel filter of slice
//     S10); runtime/cgo may be imported only by standard-library packages
//     (net and os/user pull it in when cgo is on; a non-standard importer
//     or a non-standard cgo file stays a violation); and the sub-package
//     golang.org/x/sys/cpu (not unix) may be imported only by the three
//     segmentio/asm cpu packages that the SDK's JSON encoder uses;
//   - in the guarded packages: no assembly (.s) file, no //go:linkname
//     and no //go:cgo_ directive, and every ignored file (excluded by a
//     build constraint) is pinned in closure.txt and is parsed: it must not
//     import os/exec, net, net/http, syscall, unsafe or C;
//   - and the facts below equal testdata/closure.txt exactly.
//
// closure.txt has one fact per line:
//
//	guarded <import path>          a guarded package
//	pkg <import path>              a non-standard package of the closure
//	net <importer> <net|net/http>  a closure package importing net or net/http
//	exec <importer>                a closure package importing os/exec
//	unsafe <importer>              a non-standard package importing unsafe
//	ignored <import path> <file>   a pinned ignored file of a guarded package

import (
	"bufio"
	"bytes"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// g1Pass is the output of one go list run, labelled for messages.
type g1Pass struct {
	label string
	pkgs  []listPkg
}

// bannedInClosure may not appear anywhere in the closure, except where
// [pinnedImporters] or [stdOnlyImporters] below grant a reviewed exception
// for the importers they name.
var bannedInClosure = []string{"os/exec", "plugin", "runtime/cgo"}

// sdkModule is the module path of the official MCP Go SDK, exactly as in
// go.mod. Lookalike modules exist (independent security review intake, supply-chain section);
// the exact path is part of the pin.
const sdkModule = "github.com/modelcontextprotocol/go-sdk"

// pinnedImporters maps a restricted package to the only closure packages
// that may import it (S5a). Any other importer is a violation, and the
// importers that are present are recorded as "exec"/"net"-style facts in
// closure.txt so that a change is a visible diff.
//
//   - os/exec: the SDK's mcp package (cmd.go, the client-side
//     CommandTransport). The linker drops that code from a stdio server
//     (independent security review intake, ask 3); guard G5 (S5b) checks it stays dropped.
//   - golang.org/x/sys/cpu: the three CPU-feature packages of
//     github.com/segmentio/asm, used by the SDK's JSON encoder. This is the
//     sub-package golang.org/x/sys/cpu only. The package that makes
//     system calls, golang.org/x/sys/unix, stays allowed only in
//     internal/confine (slice S10).
var pinnedImporters = map[string][]string{
	"os/exec": {sdkModule + "/mcp"},
	"golang.org/x/sys/cpu": {
		"github.com/segmentio/asm/cpu/arm",
		"github.com/segmentio/asm/cpu/arm64",
		"github.com/segmentio/asm/cpu/x86",
	},
}

// stdOnlyImporters lists restricted packages that only standard-library
// packages may import. runtime/cgo is imported by net and os/user when cgo
// is enabled (the cgo-on pass), and the SDK links net, so the cgo-on pass
// lists it. A non-standard package that imports it, or that has cgo
// files, is still a violation (the latter is checked separately).
var stdOnlyImporters = []string{"runtime/cgo"}

// importersOf returns, for one go list pass, the closure packages that
// import each path.
func importersOf(pkgs []listPkg) map[string][]listPkg {
	out := map[string][]listPkg{}
	for _, p := range pkgs {
		for _, imp := range p.Imports {
			out[imp] = append(out[imp], p)
		}
	}
	return out
}

// bannedInIgnored may not be imported by an ignored file of a guarded
// package (R3-1 (c)).
var bannedInIgnored = []string{"os/exec", "net", "net/http", "syscall", "unsafe", "C"}

// checkClosure computes the closure facts of the passes and the hard-ban
// violations. read returns a file's content (overlay-aware).
func checkClosure(module string, passes []g1Pass, read func(string) ([]byte, error)) (facts, violations []string) {
	guardPrefix := module + "/internal/mcp"
	confine := module + "/internal/confine"
	factSet, violSet := map[string]bool{}, map[string]bool{}
	viol := func(s string) { violSet[s] = true }
	for _, pass := range passes {
		importers := importersOf(pass.pkgs)
		for _, p := range pass.pkgs {
			path := p.ImportPath
			if !p.Standard {
				factSet["pkg "+path] = true
			}
			if path == "golang.org/x/tools" || strings.HasPrefix(path, "golang.org/x/tools/") {
				viol("banned package " + path + " in closure (" + pass.label + ")")
			}
			if slices.Contains(bannedInClosure, path) {
				// A banned package is tolerated only through a reviewed
				// exception: every importer must be pinned (os/exec) or
				// standard-library (runtime/cgo). "plugin" has none.
				for _, imp := range importers[path] {
					switch {
					case slices.Contains(pinnedImporters[path], imp.ImportPath):
					case slices.Contains(stdOnlyImporters, path) && imp.Standard:
					default:
						viol("banned package " + path + " imported by " + imp.ImportPath + " (" + pass.label + ")")
					}
				}
				// go list does not report runtime/cgo as an import of a package
				// with cgo files (it is implicit), so a std-only package may
				// have no recorded importer; every other banned package must
				// have one, otherwise it is reported as a plain closure
				// member. A non-standard package with cgo files is reported
				// separately below.
				if len(importers[path]) == 0 && !slices.Contains(stdOnlyImporters, path) {
					viol("banned package " + path + " in closure (" + pass.label + ")")
				}
			}
			for _, imp := range p.Imports {
				if strings.HasPrefix(imp, "golang.org/x/sys/") && path != confine && !strings.HasPrefix(path, "golang.org/x/sys/") &&
					!slices.Contains(pinnedImporters[imp], path) {
					viol(path + " imports " + imp + ": golang.org/x/sys is allowed only in internal/confine")
				}
				if imp == "net" || imp == "net/http" {
					factSet["net "+path+" "+imp] = true
				}
				if imp == "os/exec" {
					factSet["exec "+path] = true
				}
				if imp == "unsafe" && !p.Standard {
					factSet["unsafe "+path] = true
				}
			}
			if !p.Standard && len(p.CgoFiles) > 0 {
				viol(path + " has cgo files " + strings.Join(p.CgoFiles, ",") + " (" + pass.label + ")")
			}
			if !strings.HasPrefix(path, guardPrefix) {
				continue
			}
			factSet["guarded "+path] = true
			if len(p.SFiles) > 0 {
				viol(path + " has assembly files " + strings.Join(p.SFiles, ","))
			}
			for _, f := range slices.Concat(p.GoFiles, p.CgoFiles) {
				for _, d := range directives(read, filepath.Join(p.Dir, f)) {
					viol(path + "/" + f + " has directive " + d)
				}
			}
			for _, f := range p.IgnoredGoFiles {
				factSet["ignored "+path+" "+f] = true
				for _, imp := range ignoredImports(read, filepath.Join(p.Dir, f)) {
					viol("ignored file " + path + "/" + f + " imports " + imp)
				}
			}
		}
	}
	for f := range factSet {
		facts = append(facts, f)
	}
	for v := range violSet {
		violations = append(violations, v)
	}
	sort.Strings(facts)
	sort.Strings(violations)
	return facts, violations
}

// directives returns the //go:linkname and //go:cgo_ lines of a file. An
// unreadable file is reported as a directive so the guard fails closed.
func directives(read func(string) ([]byte, error), path string) []string {
	data, err := read(path)
	if err != nil {
		return []string{"<unreadable: " + err.Error() + ">"}
	}
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 16<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "//go:linkname") || strings.HasPrefix(line, "//go:cgo_") {
			out = append(out, line)
		}
	}
	return out
}

// ignoredImports parses the imports of an ignored file and returns the
// banned ones. A file that does not parse is reported, so a malformed
// file cannot hide an import.
func ignoredImports(read func(string) ([]byte, error), path string) []string {
	data, err := read(path)
	if err != nil {
		return []string{"<unreadable: " + err.Error() + ">"}
	}
	f, err := parser.ParseFile(token.NewFileSet(), path, data, parser.ImportsOnly)
	if err != nil {
		return []string{"<unparsable: " + err.Error() + ">"}
	}
	var out []string
	for _, imp := range f.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil || slices.Contains(bannedInIgnored, p) {
			out = append(out, p)
		}
	}
	return out
}

// g1Run lists the guarded closure for the given targets, with both cgo
// passes, and returns facts and violations.
func g1Run(t *testing.T, root, module, overlay string, tgts []target) ([]string, []string, error) {
	t.Helper()
	var passes []g1Pass
	for _, tg := range tgts {
		for _, cgo := range []bool{false, true} {
			pkgs, err := goList(root, listOpts{tgt: tg, cgo: cgo, overlay: overlay}, guardPattern)
			if err != nil {
				return nil, nil, err
			}
			passes = append(passes, g1Pass{label: tg.goos + "/" + tg.goarch + " cgo=" + strconv.FormatBool(cgo), pkgs: pkgs})
		}
	}
	facts, viols := checkClosure(module, passes, overlayReader(t, overlay))
	return facts, viols, nil
}

// TestG1Closure is guard G1 over the five-target matrix.
func TestG1Closure(t *testing.T) {
	root := moduleRoot(t)
	module := modulePath(t, root)
	start := time.Now()
	facts, viols, err := g1Run(t, root, module, "", targets)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("G1 over %d targets x 2 cgo passes took %v", len(targets), time.Since(start))
	for _, v := range viols {
		t.Errorf("G1 violation: %s", v)
	}
	if d := diffLines(readLines(t, "closure.txt"), facts); len(d) > 0 {
		t.Errorf("testdata/closure.txt differs from the closure (review each line):\n%s\n\nexpected file body:\n%s",
			strings.Join(d, "\n"), strings.Join(facts, "\n"))
	}
	if !slices.Contains(facts, "guarded "+module+"/internal/mcptools") {
		t.Error("internal/mcptools is not guarded: the pattern matched nothing")
	}
}

// TestG1Twins plants each banned construct through a go list overlay
// (nothing is written into the repository) and checks G1 reports it.
func TestG1Twins(t *testing.T) {
	root := moduleRoot(t)
	module := modulePath(t, root)
	committed := readLines(t, "closure.txt")
	const dir = "internal/mcptools/"
	twins := []struct {
		name  string
		files map[string]string
		// wantViol is a substring of an expected violation, or "".
		wantViol string
		// wantFact is a fact line that must be new against closure.txt, or "".
		wantFact string
	}{
		{"os/exec import", map[string]string{dir + "zz_twin.go": "package mcptools\n\nimport _ \"os/exec\"\n"},
			"banned package os/exec imported by " + module + "/internal/mcptools", ""},
		// Since S5a os/exec is in the closure through the SDK, so these two
		// twins prove the exception is per importer, not per package.
		{"os/exec import as a fact", map[string]string{dir + "zz_twin.go": "package mcptools\n\nimport _ \"os/exec\"\n"},
			"", "exec " + module + "/internal/mcptools"},
		{"runtime/cgo import by a non-standard package", map[string]string{dir + "zz_twin.go": "package mcptools\n\nimport _ \"runtime/cgo\"\n"},
			"banned package runtime/cgo imported by " + module + "/internal/mcptools", ""},
		{"x/sys/cpu import outside the pinned importers", map[string]string{dir + "zz_twin.go": "package mcptools\n\nimport _ \"golang.org/x/sys/cpu\"\n"},
			module + "/internal/mcptools imports golang.org/x/sys/cpu", ""},
		{"x/sys/unix import", map[string]string{dir + "zz_twin.go": "package mcptools\n\nimport _ \"golang.org/x/sys/unix\"\n"},
			module + "/internal/mcptools imports golang.org/x/sys/unix: golang.org/x/sys is allowed only in internal/confine", ""},
		{"net/http in unpinned package", map[string]string{dir + "zz_twin.go": "package mcptools\n\nimport _ \"net/http\"\n"},
			"", "net " + module + "/internal/mcptools net/http"},
		{"linkname", map[string]string{dir + "zz_twin.go": "package mcptools\n\nimport _ \"unsafe\"\n\n//go:linkname zzNow runtime.nanotime\nfunc zzNow() int64\n"},
			"has directive //go:linkname", ""},
		{"cgo directive", map[string]string{dir + "zz_twin.go": "package mcptools\n\n//go:cgo_import_dynamic zz zz \"zz\"\n"},
			"has directive //go:cgo_", ""},
		{"assembly file", map[string]string{dir + "zz_twin_amd64.s": "TEXT zz(SB),0,$0\n"},
			"has assembly files", ""},
		{"new package", map[string]string{
			dir + "zz_twin.go":           "package mcptools\n\nimport _ \"" + module + "/internal/mcptools/zzplanted\"\n",
			dir + "zzplanted/planted.go": "package zzplanted\n"},
			"", "pkg " + module + "/internal/mcptools/zzplanted"},
		{"cgo file", map[string]string{dir + "zz_twin_cgo.go": "package mcptools\n\nimport \"C\"\n"},
			"has cgo files", ""},
		{"tagged file importing os/exec", map[string]string{dir + "zz_twin_debug.go": "//go:build cdxdebug\n\npackage mcptools\n\nimport _ \"os/exec\"\n"},
			"imports os/exec", "ignored " + module + "/internal/mcptools zz_twin_debug.go"},
	}
	for _, tw := range twins {
		t.Run(tw.name, func(t *testing.T) {
			overlay := writeOverlay(t, root, tw.files)
			facts, viols, err := g1Run(t, root, module, overlay, targets[:1])
			if err != nil {
				t.Fatal(err)
			}
			if tw.wantViol != "" && !slices.ContainsFunc(viols, func(v string) bool { return strings.Contains(v, tw.wantViol) }) {
				t.Errorf("planted %s not reported; violations: %q", tw.name, viols)
			}
			if tw.wantFact != "" && (!slices.Contains(facts, tw.wantFact) || slices.Contains(committed, tw.wantFact)) {
				t.Errorf("planted %s does not show as a new closure line %q", tw.name, tw.wantFact)
			}
		})
	}
	// golang.org/x/sys is an indirect requirement since slice S5a (it is in
	// the SDK's closure), so a planted golang.org/x/sys/unix import now
	// lists without error: the importer rule is what refuses it, and the
	// "x/sys/unix import" twin above proves it on the real go list data.
	// The importer rule itself, on synthetic list data: only internal/confine
	// may import x/sys/unix (the pinned x/sys/cpu importers are exempt for
	// x/sys/cpu only, checked in the next subtest).
	t.Run("x/sys/unix importer rule", func(t *testing.T) {
		pkgs := []listPkg{
			{ImportPath: module + "/internal/mcptools", Imports: []string{"golang.org/x/sys/unix"}},
			{ImportPath: module + "/internal/confine", Imports: []string{"golang.org/x/sys/unix"}},
			{ImportPath: "golang.org/x/sys/unix"},
		}
		_, viols := checkClosure(module, []g1Pass{{"synthetic", pkgs}}, overlayReader(t, ""))
		bad := 0
		for _, v := range viols {
			if strings.Contains(v, "golang.org/x/sys is allowed only in internal/confine") {
				bad++
				if !strings.HasPrefix(v, module+"/internal/mcptools ") {
					t.Errorf("wrong importer reported: %s", v)
				}
			}
		}
		if bad != 1 {
			t.Errorf("want exactly the mcptools importer reported, got %q", viols)
		}
	})
	// The pinned x/sys/cpu importers are accepted for x/sys/cpu only: the
	// same importer reaching x/sys/unix is a violation.
	t.Run("pinned x/sys/cpu importers are exempt for cpu only", func(t *testing.T) {
		pkgs := []listPkg{
			{ImportPath: "github.com/segmentio/asm/cpu/x86", Imports: []string{"golang.org/x/sys/cpu", "golang.org/x/sys/unix"}},
			{ImportPath: "golang.org/x/sys/cpu"},
			{ImportPath: "golang.org/x/sys/unix"},
		}
		_, viols := checkClosure(module, []g1Pass{{"synthetic", pkgs}}, overlayReader(t, ""))
		if len(viols) != 1 || !strings.Contains(viols[0], "imports golang.org/x/sys/unix") {
			t.Errorf("want exactly the x/sys/unix import reported, got %q", viols)
		}
	})
}

// TestG1ClosureNetFree asserts, on the committed closure facts, that the
// repository's own part of the guarded closure of the read-only MCP server
// is free of net, net/http, os/exec and unsafe, and that
// internal/scenario (which cdx_validate_scenario links) is in it without
// internal/runner, internal/ledger or the generated protobuf packages (M4
// slice S3, decision M4S3-D10: internal/scenario imports the net-free
// internal/runmodel instead of internal/runner). TestG1Closure already
// proves closure.txt equals the real closure on every target, with cgo on
// and off, so a regression that re-links net fails there and here.
//
// Slice S5a adds the MCP SDK, whose closure legitimately links net,
// net/http, os/exec and unsafe. The test therefore names the pinned
// importers (the reviewed list below) instead of forbidding every fact:
// a net, exec or unsafe fact is accepted only when its importer is a
// standard-library package, an SDK package, golang.org/x/oauth2 (an
// import of the SDK's auth package), or one of the SDK's JSON and CPU
// helper packages. A repository package (anything under the module path)
// or the protobuf packages importing any of them fails here. Adding a name
// to the pinned lists is a deliberate edit that the independent security reviewer reads.
func TestG1ClosureNetFree(t *testing.T) {
	facts := readLines(t, "closure.txt")
	module := modulePath(t, moduleRoot(t))
	// pinnedNetImporters are the non-standard-library importers of net and
	// net/http: the SDK (mcp, auth, oauthex, internal/util) and the OAuth
	// 2 client library that the SDK's auth package imports.
	pinnedNetPrefixes := []string{sdkModule + "/", "golang.org/x/oauth2"}
	// pinnedUnsafePrefixes are the non-standard-library importers of
	// unsafe: the SDK's JSON encoder and its helper libraries.
	pinnedUnsafePrefixes := []string{"github.com/segmentio/asm/", "github.com/segmentio/encoding/", "golang.org/x/sys/cpu"}
	hasPrefix := func(s string, ps []string) bool {
		return slices.ContainsFunc(ps, func(p string) bool { return strings.HasPrefix(s, p) })
	}
	isStd := func(path string) bool {
		first, _, _ := strings.Cut(path, "/")
		return !strings.Contains(first, ".")
	}
	var hasScenario, hasRunmodel bool
	for _, f := range facts {
		kind, rest, _ := strings.Cut(f, " ")
		importer, _, _ := strings.Cut(rest, " ")
		switch kind {
		case "net":
			if !isStd(importer) && !hasPrefix(importer, pinnedNetPrefixes) {
				t.Errorf("closure.txt pins a net importer that is not on the reviewed list: %q", rest)
			}
		case "exec":
			// Only the SDK's mcp package, the pinned exception of G1.
			if importer != sdkModule+"/mcp" {
				t.Errorf("closure.txt pins an os/exec importer that is not the SDK's mcp package: %q", rest)
			}
		case "unsafe":
			if !hasPrefix(importer, pinnedUnsafePrefixes) {
				t.Errorf("closure.txt pins an unsafe importer that is not on the reviewed list: %q", rest)
			}
		}
		if (kind == "net" || kind == "exec" || kind == "unsafe") && (strings.HasPrefix(importer, module+"/") || strings.HasPrefix(importer, "google.golang.org/protobuf")) {
			t.Errorf("a repository or protobuf package imports net, os/exec or unsafe in the MCP closure: %q", f)
		}
		if kind != "pkg" && kind != "guarded" {
			continue
		}
		switch rest {
		case module + "/internal/scenario":
			hasScenario = true
		case module + "/internal/runmodel":
			hasRunmodel = true
		case module + "/internal/runner", module + "/internal/ledger", module + "/internal/prepared":
			t.Errorf("closure.txt contains %s; the split of M4S3-D10 is undone", rest)
		}
		if strings.Contains(rest, "/internal/prepared/pb/") || strings.HasPrefix(rest, "google.golang.org/protobuf") {
			t.Errorf("closure.txt contains protobuf package %s", rest)
		}
	}
	if !hasScenario || !hasRunmodel {
		t.Errorf("internal/scenario (%v) and internal/runmodel (%v) must be in the closure", hasScenario, hasRunmodel)
	}
}
