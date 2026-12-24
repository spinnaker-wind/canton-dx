// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package vaultstarterprivacy_test

// These tests keep the vault-starter-privacy example (M3 slice S11)
// consistent with itself and with the repository. They read files only
// and never start dpm, a JDK or a sandbox, so they run in ./ci.sh all-go.
// They do NOT prove that the Daml compiles or that the scenarios pass on
// a live sandbox: that is the job of the CI slice S11-ci (the example-check
// step of ci.sh, run in the sdk job).

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/scaffold"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
	"github.com/spinnaker-wind/canton-dx/internal/selector"
	"github.com/spinnaker-wind/canton-dx/internal/version"
)

const (
	// pkgName is the Daml package name, the example directory name and the
	// project name the multi-party template is rendered with.
	pkgName = "vault-starter-privacy"

	// inv1ID and inv2ID are the stable report assertion ids of the two
	// invariants (INV-1 and INV-2). The evaluator names an invariant
	// "invariants[<n>].never", n being its 0-based position in the
	// scenario's invariants list.
	inv1ID = "invariants[0].never"
	inv2ID = "invariants[1].never"

	// recipeRel is the mutation recipe, relative to the example directory.
	recipeRel = "mutations/inv2-borrowposition-funders-observer.recipe"
)

// extraFiles are the files the example has beyond the multi-party
// template's own files. Any other file fails TestLayoutMatchesScaffold.
var extraFiles = []string{
	"daml/Divulgence.daml",
	"doc.go",
	"example_test.go",
	"mutate.sh",
	recipeRel,
	"scenarios/divulgence-never-twin.scenario.yaml",
	"scenarios/divulgence.scenario.yaml",
}

// scenarioNames maps each scenario file to the "name:" it must carry.
var scenarioNames = map[string]string{
	"main.scenario.yaml":                  "vault-starter-privacy",
	"divulgence.scenario.yaml":            "vault-starter-privacy-divulgence",
	"divulgence-never-twin.scenario.yaml": "vault-starter-privacy-divulgence-never-twin",
}

// designNoteRel is the design note, relative to the repository root.
const designNoteRel = "docs/internal/design/m3-s11-vault-starter-privacy.md"

// repoRoot walks up from the test's working directory to the directory
// that holds go.mod, so no machine path is hard-coded.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test directory")
		}
		dir = parent
	}
}

// exampleDir returns the absolute directory of the example.
func exampleDir(t *testing.T) string {
	t.Helper()
	return filepath.Join(repoRoot(t), "examples", pkgName)
}

// readText returns the content of path as a string.
func readText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// ignoredDir reports whether name is a build or tool directory that
// .gitignore excludes, so a local dpm build does not fail these tests.
func ignoredDir(name string) bool {
	return name == ".daml" || name == ".dpm" || name == ".cdx" || name == "log"
}

// exampleFiles returns the slash-separated paths of every file under dir,
// failing on a symlink or any other non-regular file.
func exampleFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != dir && ignoredDir(d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			t.Errorf("%s is not a regular file", p)
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

// treeDigest returns one sha256 over every file's path and content under
// dir, used to prove a tree was not changed.
func treeDigest(t *testing.T, dir string) string {
	t.Helper()
	h := sha256.New()
	for _, rel := range exampleFiles(t, dir) {
		h.Write([]byte(rel + "\x00"))
		h.Write([]byte(readText(t, filepath.Join(dir, filepath.FromSlash(rel)))))
		h.Write([]byte("\x00"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// damlSource returns the text of every daml/*.daml file of dir joined.
func damlSource(t *testing.T, dir string) string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "daml", "*.daml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no Daml files under %s (%v)", dir, err)
	}
	var b strings.Builder
	for _, f := range files {
		b.WriteString(readText(t, f))
	}
	return b.String()
}

// loadScenario loads rel (under dir) with the repository's strict loader.
func loadScenario(t *testing.T, dir, rel string) *scenario.Document {
	t.Helper()
	doc, err := scenario.LoadFile(dir, rel, scenario.YAMLLoader{})
	if err != nil {
		t.Fatalf("strict load of %s: %v", rel, err)
	}
	return doc
}

// TestLayoutMatchesScaffold: the example is the multi-party scaffold plus
// the listed extras and nothing else, and the files the scaffold writes
// without a project-specific body (daml.yaml, .gitignore) are
// byte-identical to what cdx new writes for this project name.
func TestLayoutMatchesScaffold(t *testing.T) {
	dir := exampleDir(t)
	files, err := scaffold.Render("multi-party", pkgName)
	if err != nil {
		t.Fatal(err)
	}
	want := slices.Clone(extraFiles)
	for _, f := range files {
		want = append(want, f.Path)
		if f.Path == "daml.yaml" || f.Path == ".gitignore" {
			if got := readText(t, filepath.Join(dir, f.Path)); got != string(f.Data) {
				t.Errorf("%s differs from the multi-party template output:\n%s\nwant\n%s", f.Path, got, f.Data)
			}
		}
	}
	sort.Strings(want)
	if got := exampleFiles(t, dir); !slices.Equal(got, want) {
		t.Errorf("example files =\n%q\nwant (scaffold files plus extras)\n%q", got, want)
	}
	// The scaffold's module names are kept, so the layout is recognisable.
	for rel, mod := range map[string]string{"daml/Main.daml": "Main", "daml/MainTest.daml": "MainTest", "daml/Divulgence.daml": "Divulgence"} {
		if !regexp.MustCompile(`(?m)^module ` + mod + ` where$`).MatchString(readText(t, filepath.Join(dir, rel))) {
			t.Errorf("%s does not declare module %s", rel, mod)
		}
	}
	if m, err := os.Stat(filepath.Join(dir, "mutate.sh")); err != nil || m.Mode().Perm()&0o111 == 0 {
		t.Errorf("mutate.sh must be executable (stat err %v)", err)
	}
}

// TestSDKPinMatches: the SDK pinned in daml.yaml equals SDK_VERSION in
// tooling/versions.env, version.PinnedSDK and the multi-party template's
// own pin, and the Daml-LF target is the template's.
func TestSDKPinMatches(t *testing.T) {
	root := repoRoot(t)
	env := readText(t, filepath.Join(root, "tooling", "versions.env"))
	m := regexp.MustCompile(`(?m)^SDK_VERSION=(\S+)$`).FindStringSubmatch(env)
	if m == nil {
		t.Fatal("tooling/versions.env has no SDK_VERSION line")
	}
	yaml := readText(t, filepath.Join(exampleDir(t), "daml.yaml"))
	y := regexp.MustCompile(`(?m)^sdk-version:\s*(\S+)$`).FindStringSubmatch(yaml)
	if y == nil {
		t.Fatal("daml.yaml has no sdk-version line")
	}
	if y[1] != m[1] || y[1] != version.PinnedSDK {
		t.Errorf("sdk-version = %q, versions.env = %q, version.PinnedSDK = %q; all three must be equal", y[1], m[1], version.PinnedSDK)
	}
	files, err := scaffold.Render("multi-party", pkgName)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Path == "daml.yaml" && !strings.Contains(string(f.Data), "sdk-version: "+y[1]+"\n") {
			t.Errorf("the multi-party template pins a different SDK than the example's %s", y[1])
		}
	}
	if !strings.Contains(yaml, "name: "+pkgName+"\n") || !strings.Contains(yaml, "--target=2.3") {
		t.Error("daml.yaml must name the package " + pkgName + " and pin --target=2.3")
	}
}

// TestScenariosParseStrictly: every scenario YAML in scenarios/ loads with
// the strict loader and validates, and agrees with the Daml source: the
// package name and DAR path, every template, every choice, every selector.
func TestScenariosParseStrictly(t *testing.T) {
	dir := exampleDir(t)
	onDisk, err := filepath.Glob(filepath.Join(dir, "scenarios", "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range onDisk {
		names = append(names, filepath.Base(f))
	}
	sort.Strings(names)
	var wantNames []string
	for n := range scenarioNames {
		wantNames = append(wantNames, n)
	}
	sort.Strings(wantNames)
	if !slices.Equal(names, wantNames) {
		t.Fatalf("scenario files = %q, want %q", names, wantNames)
	}
	src := damlSource(t, dir)
	wantDAR := ".daml/dist/" + pkgName + "-0.0.1.dar"
	for _, file := range wantNames {
		t.Run(file, func(t *testing.T) {
			doc := loadScenario(t, dir, "scenarios/"+file)
			if doc.Name != scenarioNames[file] {
				t.Errorf("name = %q, want %q", doc.Name, scenarioNames[file])
			}
			if !slices.Equal(doc.DARs, []string{wantDAR}) {
				t.Errorf("dars = %q, want [%q]", doc.DARs, wantDAR)
			}
			seen := map[string]bool{} // ids of earlier steps
			for _, st := range doc.Steps {
				switch {
				case st.Create != nil:
					checkTemplateExists(t, src, st.Create.Template, true)
				case st.Exercise != nil:
					sel, err := selector.Parse(st.Exercise.Contract)
					if err != nil || sel.Kind != selector.KindCreated || !seen[sel.Step] {
						t.Errorf("step %q contract %q is not a selector of an earlier step (err %v)", st.ID, st.Exercise.Contract, err)
					} else {
						checkTemplateExists(t, src, sel.Template, false)
					}
					if !regexp.MustCompile(`\bchoice\s+` + regexp.QuoteMeta(st.Exercise.Choice) + `\b`).MatchString(src) {
						t.Errorf("step %q: choice %q is not in the Daml source", st.ID, st.Exercise.Choice)
					}
				default:
					t.Errorf("step %q has neither create nor exercise", st.ID)
				}
				if st.Fails {
					t.Errorf("step %q has Fails set; the example scenarios are happy-path", st.ID)
				}
				if st.Expect != nil {
					for _, pt := range append(slices.Clone(st.Expect.Visible), st.Expect.NotVisible...) {
						for _, tmpl := range pt.Templates {
							checkTemplateExists(t, src, tmpl, false)
						}
					}
				}
				seen[st.ID] = true
			}
			for _, inv := range doc.Invariants {
				checkTemplateExists(t, src, inv.Never.Sees, false)
			}
			// Validate wants the DAR file to exist: use an empty stand-in.
			ws := t.TempDir()
			if err := os.MkdirAll(filepath.Join(ws, ".daml", "dist"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(ws, filepath.FromSlash(wantDAR)), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := scenario.Validate(*doc, ws); err != nil {
				t.Errorf("Validate: %v", err)
			}
		})
	}
}

// checkTemplateExists fails unless the template reference ("Module:Entity"
// or "#package:Module:Entity") names a template in the Daml source. When
// wantPackage is true the reference must be the package-qualified form with
// this example's package name.
func checkTemplateExists(t *testing.T, src, ref string, wantPackage bool) {
	t.Helper()
	parts := strings.Split(strings.TrimPrefix(ref, "#"), ":")
	if strings.HasPrefix(ref, "#") {
		if len(parts) != 3 || parts[0] != pkgName {
			t.Errorf("template %q is not #%s:Module:Entity", ref, pkgName)
			return
		}
		parts = parts[1:]
	} else if wantPackage {
		t.Errorf("template %q must be package-qualified", ref)
		return
	}
	if len(parts) != 2 {
		t.Errorf("template %q is not Module:Entity", ref)
		return
	}
	if !strings.Contains(src, "module "+parts[0]+" where") || !regexp.MustCompile(`(?m)^template `+parts[1]+`$`).MatchString(src) {
		t.Errorf("template %s:%s is not in the Daml source", parts[0], parts[1])
	}
}

// TestInvariantsHaveStableIDs: the main scenario has exactly the two
// invariants, at the positions that give the stable ids, and the README,
// the design note and the scenario header all name those ids.
func TestInvariantsHaveStableIDs(t *testing.T) {
	dir := exampleDir(t)
	doc := loadScenario(t, dir, "scenarios/main.scenario.yaml")
	if len(doc.Invariants) != 2 {
		t.Fatalf("main scenario has %d invariants, want exactly 2", len(doc.Invariants))
	}
	want := []struct{ id, party, sees string }{
		{inv1ID, "Borrower", "Main:FunderDeposit"},
		{inv2ID, "Funder", "Main:BorrowPosition"},
	}
	for i, w := range want {
		inv := doc.Invariants[i]
		if inv.Never == nil || inv.Never.Party != w.party || inv.Never.Sees != w.sees {
			t.Errorf("invariant %d = %+v, want never {%s sees %s}", i, inv.Never, w.party, w.sees)
		}
		if id := "invariants[" + string(rune('0'+i)) + "].never"; id != w.id {
			t.Errorf("position %d gives id %q, test expects %q", i, id, w.id)
		}
	}
	// Negative visibility is only in the invariants (design decision S11-D3),
	// so a mutation names exactly one assertion.
	for _, st := range doc.Steps {
		if st.Expect != nil && len(st.Expect.NotVisible) > 0 {
			t.Errorf("step %q has not_visible; negative visibility belongs to the invariants", st.ID)
		}
	}
	scen := readText(t, filepath.Join(dir, "scenarios", "main.scenario.yaml"))
	for name, text := range map[string]string{
		"README.md":       readText(t, filepath.Join(dir, "README.md")),
		"design note":     readText(t, filepath.Join(repoRoot(t), designNoteRel)),
		"main scenario":   scen,
		"mutation recipe": readText(t, filepath.Join(dir, recipeRel)),
	} {
		if !strings.Contains(text, inv2ID) {
			t.Errorf("%s does not name %s", name, inv2ID)
		}
	}
	for name, text := range map[string]string{
		"README.md":     readText(t, filepath.Join(dir, "README.md")),
		"design note":   readText(t, filepath.Join(repoRoot(t), designNoteRel)),
		"main scenario": scen,
	} {
		for _, s := range []string{inv1ID, "INV-1", "INV-2"} {
			if !strings.Contains(text, s) {
				t.Errorf("%s does not mention %s", name, s)
			}
		}
	}
}

// TestBorrowPolarityPinned: Market.Borrow (and Deposit) are non-consuming
// in the Daml, the README and the design note say so, the Daml pins it in a
// comment, and the divulgence variant is deliberately consuming. A change
// to any one alone fails this test.
func TestBorrowPolarityPinned(t *testing.T) {
	dir := exampleDir(t)
	main := readText(t, filepath.Join(dir, "daml", "Main.daml"))
	for _, c := range []string{"Borrow", "Deposit"} {
		if !regexp.MustCompile(`(?m)^    nonconsuming choice ` + c + ` : `).MatchString(main) {
			t.Errorf("Main.Market.%s must be declared \"nonconsuming choice\"", c)
		}
		if regexp.MustCompile(`(?m)^    choice ` + c + ` : `).MatchString(main) {
			t.Errorf("Main.Market.%s is also declared consuming", c)
		}
	}
	if !regexp.MustCompile(`(?m)^    choice Repay : Int$`).MatchString(main) {
		t.Error("BorrowPosition.Repay must be a consuming choice")
	}
	if !strings.Contains(main, "Consuming: NO (pinned)") || !strings.Contains(main, "NON-CONSUMING") {
		t.Error("Main.daml must pin the polarity in its comments")
	}
	div := readText(t, filepath.Join(dir, "daml", "Divulgence.daml"))
	if !regexp.MustCompile(`(?m)^    choice ConsumingBorrow : `).MatchString(div) || strings.Contains(div, "nonconsuming choice ConsumingBorrow") {
		t.Error("Divulgence.ConsumingBorrow must be a consuming choice")
	}
	for name, text := range map[string]string{
		"README.md":   readText(t, filepath.Join(dir, "README.md")),
		"design note": readText(t, filepath.Join(repoRoot(t), designNoteRel)),
	} {
		if !strings.Contains(text, "`Market.Borrow` is **non-consuming**") && !strings.Contains(text, "`Market.Borrow` is a **non-consuming**") {
			t.Errorf("%s does not state that Market.Borrow is non-consuming", name)
		}
	}
}

// recipe is the parsed mutation recipe.
type recipe struct {
	id, invariantID, target, anchor, insert, scenario, expectExit string
}

// parseRecipe reads the KEY=VALUE recipe. A value is everything after the
// first "=", so leading spaces survive.
func parseRecipe(t *testing.T, dir string) recipe {
	t.Helper()
	var r recipe
	for _, line := range strings.Split(readText(t, filepath.Join(dir, filepath.FromSlash(recipeRel))), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("recipe line without '=': %q", line)
		}
		switch k {
		case "MUTATION_ID":
			r.id = v
		case "INVARIANT_ID":
			r.invariantID = v
		case "TARGET_FILE":
			r.target = v
		case "ANCHOR_LINE":
			r.anchor = v
		case "INSERT_AFTER_ANCHOR":
			r.insert = v
		case "SCENARIO":
			r.scenario = v
		case "EXPECT_EXIT":
			r.expectExit = v
		default:
			t.Fatalf("unknown recipe key %q", k)
		}
	}
	return r
}

// applyMutation inserts insert after the single line equal to anchor in
// text. It fails (returns false) unless the anchor occurs exactly once.
func applyMutation(text, anchor, insert string) (string, bool) {
	lines := strings.Split(text, "\n")
	var out []string
	n := 0
	for _, l := range lines {
		out = append(out, l)
		if l == anchor {
			n++
			out = append(out, insert)
		}
	}
	if n != 1 {
		return "", false
	}
	return strings.Join(out, "\n"), true
}

// copyProject copies the files of a Daml project (what mutate.sh copies)
// from src to the new directory dst.
func copyProject(t *testing.T, src, dst string) {
	t.Helper()
	for _, rel := range exampleFiles(t, src) {
		if strings.HasPrefix(rel, "mutations/") || rel == "README.md" || rel == "mutate.sh" || rel == "doc.go" || rel == "example_test.go" {
			continue
		}
		if err := os.MkdirAll(filepath.Join(dst, filepath.Dir(filepath.FromSlash(rel))), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, filepath.FromSlash(rel)), []byte(readText(t, filepath.Join(src, filepath.FromSlash(rel)))), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestMutationTwinOnTempCopy: the recipe names invariant 2 and exit 1; on a
// temporary copy it adds exactly the line "observer funders" to
// BorrowPosition and changes nothing else; the copy still loads with the
// strict loader and still holds invariant 2; and the checked-in example is
// byte-identical before and after.
func TestMutationTwinOnTempCopy(t *testing.T) {
	dir := exampleDir(t)
	before := treeDigest(t, dir)
	r := parseRecipe(t, dir)
	if r.invariantID != inv2ID || r.expectExit != "1" || r.target != "daml/Main.daml" || r.scenario != "scenarios/main.scenario.yaml" || r.id == "" {
		t.Fatalf("recipe = %+v; must target %s in daml/Main.daml, scenarios/main.scenario.yaml, exit 1", r, inv2ID)
	}
	if strings.TrimSpace(r.insert) != "observer funders" {
		t.Errorf("recipe inserts %q, want the single line observer funders", r.insert)
	}
	clean := readText(t, filepath.Join(dir, "daml", "Main.daml"))
	if got := strings.Count(clean, r.anchor+"\n"); got != 1 {
		t.Fatalf("the anchor line occurs %d times in the clean model, want exactly 1", got)
	}

	copyDir := filepath.Join(t.TempDir(), "mutant")
	copyProject(t, dir, copyDir)
	mutated, ok := applyMutation(readText(t, filepath.Join(copyDir, "daml", "Main.daml")), r.anchor, r.insert)
	if !ok {
		t.Fatal("the mutation did not apply exactly once")
	}
	if err := os.WriteFile(filepath.Join(copyDir, "daml", "Main.daml"), []byte(mutated), 0o600); err != nil {
		t.Fatal(err)
	}

	// Exactly one line was added, it is the recipe's line, and it sits in
	// the BorrowPosition template (after "template BorrowPosition").
	cl, ml := strings.Split(clean, "\n"), strings.Split(mutated, "\n")
	if len(ml) != len(cl)+1 {
		t.Fatalf("mutant has %d lines, clean %d; want exactly one more", len(ml), len(cl))
	}
	if !strings.Contains(mutated, "\n"+r.anchor+"\n"+r.insert+"\n") {
		t.Error("the inserted line does not directly follow the anchor line")
	}
	if i := strings.Index(mutated, "template BorrowPosition"); i < 0 || strings.Index(mutated, r.insert) < i {
		t.Error("the inserted line is not inside the BorrowPosition template")
	}
	if strings.Contains(clean, "observer funders\n") {
		t.Error("the clean model already contains the observer funders line")
	}
	// Every other copied file is byte-identical to the checked-in one.
	for _, rel := range exampleFiles(t, copyDir) {
		if rel == "daml/Main.daml" {
			continue
		}
		if readText(t, filepath.Join(copyDir, filepath.FromSlash(rel))) != readText(t, filepath.Join(dir, filepath.FromSlash(rel))) {
			t.Errorf("%s differs between the copy and the example", rel)
		}
	}
	// The mutant still loads and still asserts invariant 2 unchanged.
	doc := loadScenario(t, copyDir, r.scenario)
	if len(doc.Invariants) != 2 || doc.Invariants[1].Never == nil || doc.Invariants[1].Never.Party != "Funder" || doc.Invariants[1].Never.Sees != "Main:BorrowPosition" {
		t.Errorf("mutant scenario invariants = %+v; invariant 2 must still be never {Funder sees Main:BorrowPosition}", doc.Invariants)
	}
	if after := treeDigest(t, dir); after != before {
		t.Error("the checked-in example changed while the mutation was tested")
	}
}

// TestMutationAnchorGuardTwin is the failing twin of the anchor rule: an
// anchor that occurs twice, or not at all, applies no mutation.
func TestMutationAnchorGuardTwin(t *testing.T) {
	if _, ok := applyMutation("a\nb\na\n", "a", "x"); ok {
		t.Error("an anchor that occurs twice must not apply")
	}
	if _, ok := applyMutation("a\nb\n", "c", "x"); ok {
		t.Error("an anchor that does not occur must not apply")
	}
	if got, ok := applyMutation("a\nb\n", "a", "x"); !ok || got != "a\nx\nb\n" {
		t.Errorf("single anchor = %q, %v", got, ok)
	}
}

// TestMutateScriptMatchesGoApplier: mutate.sh and the Go applier make
// byte-identical mutants. It skips when bash is not installed.
func TestMutateScriptMatchesGoApplier(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	dir := exampleDir(t)
	before := treeDigest(t, dir)
	r := parseRecipe(t, dir)
	byScript := filepath.Join(t.TempDir(), "by-script")
	cmd := exec.Command(bash, filepath.Join(dir, "mutate.sh"), byScript)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("mutate.sh: %v\n%s", err, out)
	}
	byGo := filepath.Join(t.TempDir(), "by-go")
	copyProject(t, dir, byGo)
	mutated, ok := applyMutation(readText(t, filepath.Join(byGo, "daml", "Main.daml")), r.anchor, r.insert)
	if !ok {
		t.Fatal("the mutation did not apply")
	}
	if err := os.WriteFile(filepath.Join(byGo, "daml", "Main.daml"), []byte(mutated), 0o600); err != nil {
		t.Fatal(err)
	}
	if a, b := exampleFiles(t, byScript), exampleFiles(t, byGo); !slices.Equal(a, b) {
		t.Fatalf("file lists differ: script %q, go %q", a, b)
	}
	if treeDigest(t, byScript) != treeDigest(t, byGo) {
		t.Error("mutate.sh and the Go applier produced different copies")
	}
	// A second run to the same destination must refuse, and a destination
	// inside the example must refuse; the example stays unchanged.
	if err := exec.Command(bash, filepath.Join(dir, "mutate.sh"), byScript).Run(); err == nil {
		t.Error("mutate.sh overwrote an existing destination")
	}
	if err := exec.Command(bash, filepath.Join(dir, "mutate.sh"), filepath.Join(dir, "inside")).Run(); err == nil {
		t.Error("mutate.sh wrote inside the example directory")
	}
	if treeDigest(t, dir) != before {
		t.Error("the checked-in example changed while mutate.sh was tested")
	}
}

// TestDivulgenceCase: the INFO-7 case holds a passing scenario that asserts
// the divulged nested node visible to the funder, and a failing twin whose
// only assertion is the funder's never-sees invariant on that node; both
// use the consuming borrow of Divulgence.
func TestDivulgenceCase(t *testing.T) {
	dir := exampleDir(t)
	pass := loadScenario(t, dir, "scenarios/divulgence.scenario.yaml")
	var seen bool
	for _, st := range pass.Steps {
		if st.ID != "consuming-borrow" || st.Expect == nil {
			continue
		}
		for _, pt := range st.Expect.Visible {
			if pt.Party == "Funder" && slices.Contains(pt.Templates, "Divulgence:DivulgedPosition") {
				seen = true
			}
		}
	}
	if !seen {
		t.Error("divulgence.scenario.yaml must assert Funder visible Divulgence:DivulgedPosition at step consuming-borrow")
	}
	if len(pass.Invariants) != 0 {
		t.Error("the passing divulgence scenario must carry no invariant (that is the twin)")
	}
	twin := loadScenario(t, dir, "scenarios/divulgence-never-twin.scenario.yaml")
	if len(twin.Invariants) != 1 || twin.Invariants[0].Never == nil || twin.Invariants[0].Never.Party != "Funder" || twin.Invariants[0].Never.Sees != "Divulgence:DivulgedPosition" {
		t.Errorf("twin invariants = %+v, want exactly never {Funder sees Divulgence:DivulgedPosition}", twin.Invariants)
	}
	if !slices.EqualFunc(pass.Steps, twin.Steps, func(a, b scenario.Step) bool { return a.ID == b.ID && a.Exercise == nil == (b.Exercise == nil) }) {
		t.Error("the twin must run the same steps as the passing scenario")
	}
	for _, name := range []string{"README.md", designNoteRel} {
		path := filepath.Join(dir, name)
		if name == designNoteRel {
			path = filepath.Join(repoRoot(t), designNoteRel)
		}
		text := readText(t, path)
		want := []string{"OBSERVED-PRESENT", "Divulgence:DivulgedPosition"}
		if name == designNoteRel {
			want = append(want, "INFO-7")
		}
		for _, s := range want {
			if !strings.Contains(text, s) {
				t.Errorf("%s does not mention %s", name, s)
			}
		}
	}
}

// secretPatterns are shapes that must never appear in the example: a token
// prefix, a private key block, a long base64 or hex run that looks like a
// credential, or an assignment of a secret-like name.
var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
	regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
	regexp.MustCompile(`xox[abprs]-[A-Za-z0-9-]{10,}`),
	regexp.MustCompile(`eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`),
	regexp.MustCompile(`(?i)(secret|token|passw(or)?d|api[_-]?key)\s*[:=]\s*\S+`),
	regexp.MustCompile(`[A-Za-z0-9+/]{60,}={0,2}`),
}

// internalPathHints are substrings that name a machine path or an internal
// work area. None may appear in a public example.
var internalPathHints = []string{"/workspace", "/home/", "/Users/", "/root/", "/tmp/", "grok-build", "C:\\"}

// ownerNameDigest is the SHA-256 of the lower-case owner first name that
// must never appear in the checked documents. Only the digest is stored, so
// neither this file nor its comments spell the name, not even in pieces
// (independent security review S9 INFO-2, fixed in M4-S11). The check is not weakened: a word
// matches exactly when its lower-case form has this digest, which is the
// same set of matches as the earlier case-insensitive whole-word pattern.
const ownerNameDigest = "2d1d92b1f4cc7fd3ef215da88c2826ab3ec2ced95b388b395b658c41b349c90e"

// containsOwnerName reports whether text contains the owner first name as a
// whole word, ignoring case. A word is a maximal run of ASCII letters,
// digits and underscore, which is how the earlier pattern's \b boundary
// split the text.
func containsOwnerName(text string) bool {
	isWord := func(c byte) bool {
		return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
	}
	for i := 0; i < len(text); {
		if !isWord(text[i]) {
			i++
			continue
		}
		j := i
		for j < len(text) && isWord(text[j]) {
			j++
		}
		sum := sha256.Sum256([]byte(strings.ToLower(text[i:j])))
		if hex.EncodeToString(sum[:]) == ownerNameDigest {
			return true
		}
		i = j
	}
	return false
}

// TestNoPlaceholdersSecretsPathsOrOwnerName: every text file of the example,
// and the design note, is free of template placeholders, secrets, internal
// paths, the owner's first name, and hidden or control characters.
func TestNoPlaceholdersSecretsPathsOrOwnerName(t *testing.T) {
	dir := exampleDir(t)
	type file struct{ name, text string }
	var files []file
	for _, rel := range exampleFiles(t, dir) {
		// This test file and doc.go hold the patterns themselves.
		if rel == "example_test.go" {
			continue
		}
		files = append(files, file{rel, readText(t, filepath.Join(dir, filepath.FromSlash(rel)))})
	}
	files = append(files, file{designNoteRel, readText(t, filepath.Join(repoRoot(t), designNoteRel))})
	for _, f := range files {
		if strings.Contains(f.text, "__CDX_") || strings.Contains(f.text, "{{") {
			t.Errorf("%s keeps a template placeholder", f.name)
		}
		for _, p := range secretPatterns {
			if m := p.FindString(f.text); m != "" {
				t.Errorf("%s matches the secret pattern %s", f.name, p)
			}
		}
		for _, h := range internalPathHints {
			if strings.Contains(f.text, h) {
				t.Errorf("%s contains the internal path hint %q", f.name, h)
			}
		}
		if containsOwnerName(f.text) {
			t.Errorf("%s contains the owner's first name", f.name)
		}
		for i, r := range f.text {
			if r > 0x7e || (r < 0x20 && r != '\n') {
				t.Errorf("%s has a non-ASCII or control character %U at byte %d", f.name, r, i)
				break
			}
		}
		if bytes.Contains([]byte(f.text), []byte("\r")) {
			t.Errorf("%s has a carriage return", f.name)
		}
	}
}

// TestHygieneTwins are the failing twins of the hygiene patterns: each
// pattern matches a planted bad value, so the check above cannot pass
// vacuously.
func TestHygieneTwins(t *testing.T) {
	bad := []string{
		"token = ghp_" + strings.Repeat("a", 24),
		"github_pat_" + strings.Repeat("A", 30),
		"-----BEGIN RSA PRIVATE KEY-----",
		"AKIA" + strings.Repeat("A", 16),
		"password: hunter2",
		"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ4In0.abcdefghij",
	}
	for _, b := range bad {
		hit := false
		for _, p := range secretPatterns {
			if p.MatchString(b) {
				hit = true
			}
		}
		if !hit {
			t.Errorf("no secret pattern matches the planted value %q", b)
		}
	}
	if !containsOwnerName("hello " + "Se" + "an" + ".") {
		t.Error("the owner-name pattern misses a planted name")
	}
}

// ciScriptRel is the CI script, relative to the repository root. It holds the
// assertion-id lists that the live example-check step (M3 slice S11-ci) requires.
const ciScriptRel = "ci.sh"

// ciIDList returns the quoted ids of the bash array that sits between the
// markers "# BEGIN example-ids <name>" and "# END example-ids <name>" in the
// text of ci.sh, in file order. It fails the test if the markers are missing
// or hold anything but one double-quoted id per line plus the array brackets.
func ciIDList(t *testing.T, ci, name string) []string {
	t.Helper()
	begin := "# BEGIN example-ids " + name + "\n"
	end := "# END example-ids " + name + "\n"
	i := strings.Index(ci, begin)
	j := strings.Index(ci, end)
	if i < 0 || j < i || strings.Count(ci, begin) != 1 || strings.Count(ci, end) != 1 {
		t.Fatalf("ci.sh does not hold exactly one BEGIN/END pair for example-ids %s", name)
	}
	var ids []string
	for _, line := range strings.Split(ci[i+len(begin):j], "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasSuffix(line, "=(") || line == ")" {
			continue
		}
		if len(line) < 3 || line[0] != '"' || line[len(line)-1] != '"' {
			t.Fatalf("ci.sh example-ids %s: unexpected line %q", name, line)
		}
		ids = append(ids, line[1:len(line)-1])
	}
	return ids
}

// scenarioAssertionIDs rebuilds, from a loaded scenario, the report assertion
// ids that the evaluator gives its "expect" and "invariants" entries (see
// internal/evaluate: "<step>.expect.visible[<party>][<template>]",
// "<step>.expect.not_visible[...]", "<step>.expect.authorizers" and
// "invariants[<n>].never"). A step's own "<step>.fails" assertion is not
// included: example-check requires every assertion to pass without listing it.
func scenarioAssertionIDs(doc *scenario.Document) []string {
	var ids []string
	for _, st := range doc.Steps {
		if st.Expect == nil {
			continue
		}
		for _, pt := range st.Expect.Visible {
			for _, tmpl := range pt.Templates {
				ids = append(ids, st.ID+".expect.visible["+pt.Party+"]["+tmpl+"]")
			}
		}
		for _, pt := range st.Expect.NotVisible {
			for _, tmpl := range pt.Templates {
				ids = append(ids, st.ID+".expect.not_visible["+pt.Party+"]["+tmpl+"]")
			}
		}
		if st.Expect.Authorizers != nil {
			ids = append(ids, st.ID+".expect.authorizers")
		}
	}
	for n := range doc.Invariants {
		ids = append(ids, "invariants["+strconv.Itoa(n)+"].never")
	}
	return ids
}

// sameSet reports whether a and b hold the same strings, ignoring order,
// with no duplicates in either.
func sameSet(a, b []string) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	sort.Strings(x)
	sort.Strings(y)
	return slices.Equal(x, y) && len(slices.Compact(slices.Clone(x))) == len(x)
}

// TestCIAssertionIDsMatchScenarios: the assertion ids that the live
// example-check CI step requires (the EXAMPLE_*_IDS arrays of ci.sh) are
// exactly the ids the three scenarios produce, so a change to a scenario
// that is not mirrored in ci.sh fails here, in ./ci.sh all-go, instead of
// first failing in the sdk job. It also pins the ids that the mutation twin
// and the divulgence twin must name, to the invariants of the scenarios.
func TestCIAssertionIDsMatchScenarios(t *testing.T) {
	dir := exampleDir(t)
	ci := readText(t, filepath.Join(repoRoot(t), ciScriptRel))
	for _, c := range []struct{ list, file string }{
		{"main", "main.scenario.yaml"},
		{"divulgence", "divulgence.scenario.yaml"},
		{"twin", "divulgence-never-twin.scenario.yaml"},
	} {
		got := ciIDList(t, ci, c.list)
		want := scenarioAssertionIDs(loadScenario(t, dir, "scenarios/"+c.file))
		if !sameSet(got, want) {
			t.Errorf("ci.sh example-ids %s =\n%q\nwant the ids of %s\n%q", c.list, got, c.file, want)
		}
	}
	// The divulged nested-node assertion that must carry derived "witness".
	witness := "consuming-borrow.expect.visible[Funder][Divulgence:DivulgedPosition]"
	if !strings.Contains(ci, "EXAMPLE_DIV_WITNESS_ID=\""+witness+"\"") || !slices.Contains(ciIDList(t, ci, "divulgence"), witness) {
		t.Errorf("ci.sh must name %s as EXAMPLE_DIV_WITNESS_ID and list it among the divulgence ids", witness)
	}
	// The mutation twin must fail invariant 2 only; the divulgence twin invariant 1 only.
	for _, s := range []string{
		"example_py fail \"$mut_rep\" \"" + inv2ID + "\" OBSERVED-PRESENT \"" + inv1ID + "\"",
		"example_py fail \"$twin_rep\" \"" + inv1ID + "\" OBSERVED-PRESENT",
	} {
		if !strings.Contains(ci, s) {
			t.Errorf("ci.sh lacks the check %s", s)
		}
	}
}

// TestCIAssertionIDTwin is the failing twin of the check above: a scenario
// with one more expectation, or a list with one id fewer, is not the same set.
func TestCIAssertionIDTwin(t *testing.T) {
	doc := loadScenario(t, exampleDir(t), "scenarios/main.scenario.yaml")
	ids := scenarioAssertionIDs(doc)
	if len(ids) != 12 {
		t.Fatalf("main scenario yields %d ids, want 12 (README, design note section 3)", len(ids))
	}
	if sameSet(ids, ids[1:]) || sameSet(ids, append(slices.Clone(ids), "x.expect.authorizers")) || sameSet(ids, append(slices.Clone(ids), ids[0])) {
		t.Error("sameSet accepted a list with a missing, an extra or a duplicate id")
	}
	if !sameSet(ids, slices.Clone(ids)) {
		t.Error("sameSet refused an identical list")
	}
}
