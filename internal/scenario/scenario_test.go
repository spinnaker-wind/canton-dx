// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/spinnaker-wind/canton-dx/internal/runner"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
)

// baseDoc returns a small legal document used as the success
// baseline. Tests copy it and change one field so a failure maps
// to one rule. The single step acts as Alice and names user Alice.
//
// The result is a fresh [Document] value, independent of earlier
// callers.
func baseDoc() Document {
	return Document{
		Name:    "demo",
		Parties: []string{"Alice"},
		Users:   []string{"Alice"},
		Steps:   []Step{{ID: "createNote", ActAs: []string{"Alice"}, User: "Alice", Create: &runner.Create{Template: "Mod:T"}}},
	}
}

// tweak returns a baseline copy after edit runs so a table row
// can change one field without sharing state with other rows.
//
// edit receives a pointer to the copy and may replace slices or
// maps on it. It must be non-nil.
//
// The result is the edited copy.
func tweak(edit func(*Document)) Document {
	// d is the fresh baseline copy that edit is allowed to change.
	d := baseDoc()
	edit(&d)
	return d
}

// TestValidate checks that a document has at least one step, that
// every step has a non-empty ActAs, a unique legal id, and exactly
// one of Create or Exercise, that declared party names are
// non-empty and unique, that party and user refs are declared,
// that a non-empty Step.User is a legal user id, that secrets
// are '#'-free, and that DAR paths exist as regular files.
// Each row changes one fact so a failure maps to one rule.
func TestValidate(t *testing.T) {
	t.Parallel()
	// dir is a temporary workspace for DAR rows only. Format: an
	// absolute temp path, cleaned up by the testing package.
	dir := t.TempDir()
	// The fixture directory, a regular archive, and a
	// directory-shaped path are created once for the DAR rows.
	// err is why one of those writes failed.
	for _, err := range []error{os.MkdirAll(filepath.Join(dir, "lib"), 0o755), os.WriteFile(filepath.Join(dir, "lib", "app.dar"), []byte("dar"), 0o644), os.Mkdir(filepath.Join(dir, "lib", "not-a-dar"), 0o755)} {
		if err != nil {
			t.Fatal(err)
		}
	}

	// row is one Validate case: a document, an optional
	// workspace root, and the sentinel that must be wrapped
	// (nil means the document should pass).
	type row struct {
		// name is the unique subtest label for the rule
		// under check, for example "a duplicate step id is rejected".
		name string
		// doc is the in-memory document to validate.
		doc Document
		// root is the workspace directory; empty is legal
		// when doc.DARs is empty.
		root string
		// want is the sentinel Validate must wrap, or nil
		// when the document should pass.
		want error
	}
	// dirtyParty is an undeclared party name that carries ESC,
	// CSI, a C1 control, and a right-to-left override, so the
	// error detail can be checked for sanitization.
	dirtyParty := "Bank\x1b[31m" + string(rune(0x9b)) + "m" + string(rune(0x202e)) + "OK"
	// cases is the full table. Documents are built with tweak
	// so rows cannot mutate each other.
	cases := []row{
		{name: "a document with no DAR paths passes", doc: baseDoc(), want: nil},
		{name: "a document with no steps is rejected", doc: tweak(func(d *Document) { d.Steps = nil }), want: ErrNoSteps},
		{name: "a step with no ActAs party is rejected", doc: tweak(func(d *Document) { d.Steps[0].ActAs = nil }), want: ErrEmptyActAs},
		{name: "a step with neither create nor exercise is rejected", doc: tweak(func(d *Document) { d.Steps[0].Create = nil }), want: ErrStepAction},
		{name: "a step with both create and exercise is rejected", doc: tweak(func(d *Document) { d.Steps[0].Exercise = &runner.Exercise{Choice: "Archive"} }), want: ErrStepAction},
		{name: "a step user id with a space is invalid", doc: tweak(func(d *Document) { d.Steps[0].User = "bad user" }), want: ErrInvalidUser},
		{name: "a legal step user id is accepted", doc: tweak(func(d *Document) { d.Users = []string{"observer-alice"}; d.Steps[0].User = "observer-alice" }), want: nil},
		{name: "a document with a regular DAR file passes", doc: tweak(func(d *Document) { d.DARs = []string{"lib/app.dar"} }), root: dir},
		{name: "a secret value without '#' passes", doc: tweak(func(d *Document) { d.Secrets = NewSecrets(map[string]string{"tok": "clean"}) })},
		{name: "a duplicate step id is rejected", doc: tweak(func(d *Document) { d.Steps = append(d.Steps, d.Steps[0]) }), want: ErrDuplicateStep},
		{name: "a step id with a space is invalid", doc: tweak(func(d *Document) { d.Steps[0].ID = "step 1" }), want: ErrInvalidStep},
		{name: "an empty step id is invalid", doc: tweak(func(d *Document) { d.Steps[0].ID = "" }), want: ErrInvalidStep},
		{name: "an undeclared ActAs party is rejected", doc: tweak(func(d *Document) { d.Steps[0].ActAs = []string{"Bank"} }), want: ErrUnknownParty},
		{name: "an empty party name is rejected", doc: tweak(func(d *Document) { d.Parties = []string{"Alice", ""} }), want: ErrEmptyParty},
		{name: "a duplicate party name is rejected", doc: tweak(func(d *Document) { d.Parties = []string{"Alice", "Alice"} }), want: ErrDuplicateParty},
		{name: "an undeclared step user is rejected", doc: tweak(func(d *Document) { d.Steps[0].User = "Bank" }), want: ErrUnknownUser},
		{name: "a secret value that contains '#' is rejected", doc: tweak(func(d *Document) { d.Secrets = NewSecrets(map[string]string{"tok": "ab#cd"}) }), want: ErrSecretHash},
		{name: "a missing DAR path is rejected", doc: tweak(func(d *Document) { d.DARs = []string{"lib/missing.dar"} }), root: dir, want: ErrMissingDAR},
		{name: "a directory used as a DAR path is invalid", doc: tweak(func(d *Document) { d.DARs = []string{"lib/not-a-dar"} }), root: dir, want: ErrInvalidDAR},
		{name: "a DAR path that escapes the workspace is invalid", doc: tweak(func(d *Document) { d.DARs = []string{"../escape.dar"} }), root: dir, want: ErrInvalidDAR},
		{name: "an empty DAR path is invalid", doc: tweak(func(d *Document) { d.DARs = []string{""} }), root: dir, want: ErrInvalidDAR},
		{name: "a DAR path that starts with '-' is invalid", doc: tweak(func(d *Document) { d.DARs = []string{"-bad.dar"} }), root: dir, want: ErrInvalidDAR},
		{name: "a dotted leading-dash DAR path is invalid", doc: tweak(func(d *Document) { d.DARs = []string{"./-bad.dar"} }), root: dir, want: ErrInvalidDAR},
		{name: "a nested leading-dash DAR path is invalid", doc: tweak(func(d *Document) { d.DARs = []string{"lib/-bad.dar"} }), root: dir, want: ErrInvalidDAR},
		{name: "a mid-path leading-dash DAR segment is invalid", doc: tweak(func(d *Document) { d.DARs = []string{"a/-b/app.dar"} }), root: dir, want: ErrInvalidDAR},
		{name: "a DAR path with a '..' segment is invalid", doc: tweak(func(d *Document) { d.DARs = []string{"a/../app.dar"} }), root: dir, want: ErrInvalidDAR},
		{name: "an absolute DAR path is invalid", doc: tweak(func(d *Document) { d.DARs = []string{"/etc/passwd"} }), root: dir, want: ErrInvalidDAR},
		{name: "a DAR path that contains a NUL byte is invalid", doc: tweak(func(d *Document) { d.DARs = []string{"lib/app\x00.dar"} }), root: dir, want: ErrInvalidDAR},
		{name: "a DAR path that contains a backslash is invalid", doc: tweak(func(d *Document) { d.DARs = []string{`..\escape.dar`} }), root: dir, want: ErrInvalidDAR},
		{name: "DAR paths without a workspace root are rejected", doc: tweak(func(d *Document) { d.DARs = []string{"lib/app.dar"} }), want: ErrNoWorkspace},
		{name: "a control and bidi party name is sanitized in the error", doc: tweak(func(d *Document) { d.Steps[0].ActAs = []string{dirtyParty} }), want: ErrUnknownParty},
	}
	// tc is one table row, closed over by the subtest. The range
	// index is discarded because rows are identified by tc.name.
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// err is the Validate result for this row.
			err := Validate(tc.doc, tc.root)
			if (tc.want == nil) != (err == nil) || (err != nil && !errors.Is(err, tc.want)) {
				t.Fatalf("Validate() error = %v, want %v", err, tc.want)
			}
			if tc.want == ErrSecretHash && (err == nil || strings.Contains(err.Error(), "ab#cd") || !strings.Contains(err.Error(), "tok")) {
				t.Fatalf("secret error %q leaked the value or omitted the key", err)
			}
			if tc.want == ErrUnknownParty && strings.Contains(tc.doc.Steps[0].ActAs[0], "\x1b") {
				// text is the formatted error; it must not
				// contain the raw controls, and it must
				// contain the sanitized party name.
				text := ""
				if err != nil {
					text = err.Error()
				}
				if strings.Contains(text, "\x1b") || strings.Contains(text, "\u009b") || strings.Contains(text, "\u202e") || !strings.Contains(text, sanitize.String(dirtyParty)) {
					t.Fatalf("error %q was not sanitized", text)
				}
			}
		})
	}

	t.Run("a leaf symlink DAR is not a regular file", func(t *testing.T) {
		// err records why the leaf-symlink fixture could not
		// be created. Skip with a reason rather than drop
		// the row when this filesystem cannot represent a
		// symlink.
		if err := os.Symlink("app.dar", filepath.Join(dir, "lib", "link.dar")); err != nil {
			t.Skipf("cannot create a symlink on this filesystem: %v", err)
		}
		// doc lists the symlink leaf, which must be invalid.
		doc := tweak(func(d *Document) { d.DARs = []string{"lib/link.dar"} })
		// err is the Validate result for the symlink leaf.
		err := Validate(doc, dir)
		if !errors.Is(err, ErrInvalidDAR) {
			t.Fatalf("Validate() error = %v, want %v", err, ErrInvalidDAR)
		}
	})
	t.Run("an intermediate symlink DAR path is invalid", func(t *testing.T) {
		// err is why the real directory under the intermediate
		// symlink could not be created.
		if err := os.Mkdir(filepath.Join(dir, "realdir"), 0o755); err != nil {
			t.Fatal(err)
		}
		// err is why the archive inside that directory could
		// not be written.
		if err := os.WriteFile(filepath.Join(dir, "realdir", "app.dar"), []byte("dar"), 0o644); err != nil {
			t.Fatal(err)
		}
		// err is why the intermediate symlink could not be
		// created. Skip with a reason when this filesystem
		// cannot represent a symlink.
		if err := os.Symlink("realdir", filepath.Join(dir, "symdir")); err != nil {
			t.Skipf("cannot create a symlink on this filesystem: %v", err)
		}
		// doc lists a file reached through a symlink
		// directory, which must be invalid.
		doc := tweak(func(d *Document) { d.DARs = []string{"symdir/app.dar"} })
		// err is the Validate result for the intermediate symlink.
		err := Validate(doc, dir)
		if !errors.Is(err, ErrInvalidDAR) {
			t.Fatalf("Validate() error = %v, want %v", err, ErrInvalidDAR)
		}
	})
	t.Run("a DAR path with a newline is escaped in the error", func(t *testing.T) {
		t.Parallel()
		// dirty is a missing relative DAR path that carries a
		// CSI sequence, a newline, and a tab, so the error
		// text can be checked for path-display escaping.
		dirty := "lib/app\x1b[31m\n\t.dar"
		// doc lists only that missing path so Validate fails
		// on the DAR check.
		doc := tweak(func(d *Document) { d.DARs = []string{dirty} })
		// err is the Validate result for the dirty path.
		err := Validate(doc, dir)
		if !errors.Is(err, ErrMissingDAR) {
			t.Fatalf("Validate() error = %v, want %v", err, ErrMissingDAR)
		}
		// text is the formatted error; it must stay on one
		// line, drop the CSI sequence, and show newline and
		// tab as visible escapes.
		text := err.Error()
		if strings.ContainsAny(text, "\x1b\n\t") || !strings.Contains(text, `\n`) || !strings.Contains(text, `\t`) || !strings.Contains(text, "app") {
			t.Fatalf("error %q was not escaped for a one-line log", text)
		}
	})
	t.Run("a workspace root open error is sanitized", func(t *testing.T) {
		t.Parallel()
		// dirtyRoot is a missing workspace path that carries a
		// CSI sequence, a newline, and a tab, so the open error
		// text can be checked for path-display escaping.
		dirtyRoot := filepath.Join(dir, "miss\x1b[31m\n\ting")
		// doc lists a DAR so Validate opens the workspace root.
		doc := tweak(func(d *Document) { d.DARs = []string{"lib/app.dar"} })
		// err is the Validate result when the root cannot be
		// opened.
		err := Validate(doc, dirtyRoot)
		if err == nil || errors.Is(err, ErrNoWorkspace) || errors.Is(err, ErrMissingDAR) || errors.Is(err, ErrInvalidDAR) {
			t.Fatalf("Validate() error = %v, want a workspace-root open error", err)
		}
		// text is the formatted error; it must stay on one
		// line, drop the CSI sequence, and show newline and
		// tab as visible escapes.
		text := err.Error()
		if strings.ContainsAny(text, "\x1b\n\t") || !strings.Contains(text, `\n`) || !strings.Contains(text, `\t`) || !strings.Contains(text, "miss") {
			t.Fatalf("error %q was not escaped for a one-line log", text)
		}
	})
}

// TestToRunnerCopiesStableFields checks that ToRunner keeps Name,
// Parties, and the runner-facing step fields, including ActAs,
// Exercise, and Fails, and drops Version, Users, Secrets, and
// DARs. It also asserts Step.User behavior explicitly: the
// document step has a User, and if the runner step type gains a
// User field, ToRunner must copy it.
func TestToRunnerCopiesStableFields(t *testing.T) {
	t.Parallel()
	// doc is a fully populated document, including fields the
	// runner type cannot represent, so the test can see they
	// are dropped rather than accidentally copied.
	doc := baseDoc()
	doc.Version, doc.DARs, doc.Secrets, doc.Steps[0].Exercise, doc.Steps[0].Fails = "1", []string{"lib/app.dar"}, NewSecrets(map[string]string{"tok": "clean"}), &runner.Exercise{Choice: "Archive"}, true
	if doc.Steps[0].User != "Alice" {
		t.Fatalf("document User = %q, want Alice as the source of the User check", doc.Steps[0].User)
	}
	// got is the runner scenario produced from doc.
	got := doc.ToRunner()
	if got.Name != "demo" || len(got.Parties) != 1 || got.Parties[0] != "Alice" || len(got.Steps) != 1 || got.Steps[0].ID != "createNote" || len(got.Steps[0].ActAs) != 1 || got.Steps[0].ActAs[0] != "Alice" || got.Steps[0].Create != doc.Steps[0].Create || got.Steps[0].Exercise != doc.Steps[0].Exercise || !got.Steps[0].Fails {
		t.Fatalf("ToRunner() = %+v", got)
	}
	// f is the User field of the runner step type when that
	// field exists, and ok is true in that case. A present
	// field that does not hold the document User fails; a
	// copied field, or a type with no User field, passes.
	if f, ok := reflect.TypeOf(got.Steps[0]).FieldByName("User"); ok && reflect.ValueOf(got.Steps[0]).FieldByName(f.Name).String() != doc.Steps[0].User {
		t.Fatal("runner.Step has a User field; ToRunner must copy Step.User")
	}
}

// TestDocumentSecretsRedacted checks that fmt formatting of a
// Document, a *Document, and a struct that contains a Document
// never prints a secret value, across Sprint, Sprintln, and the
// listed verbs, and that %T still names the type.
func TestDocumentSecretsRedacted(t *testing.T) {
	t.Parallel()
	// secret is the distinctive value that must never appear
	// in formatted output, including as hex.
	const secret = "s3cret-value"
	// doc holds that secret behind NewSecrets.
	doc := baseDoc()
	doc.Secrets = NewSecrets(map[string]string{"tok": secret})
	// boxed is a nested holder, so a dump of a struct field
	// is covered as well as the value and pointer forms.
	type boxed struct{ Doc Document }
	// bad is "%w", kept in a variable so go vet's printf
	// check allows the verb on a non-error value.
	bad := "%w"
	// subject is one value fmt will print: the document, a
	// pointer to it, or a struct that contains it. The range
	// index is discarded because each value is identified by
	// its %T output on failure.
	for _, subject := range []any{doc, &doc, boxed{Doc: doc}} {
		// item pairs a verb, Sprint, or Sprintln with the
		// formatted text of subject. The range index is
		// discarded because item[0] names the verb.
		for _, item := range [][2]string{
			{"Sprint", fmt.Sprint(subject)},
			{"Sprintln", fmt.Sprintln(subject)},
			{"%v", fmt.Sprintf("%v", subject)},
			{"%+v", fmt.Sprintf("%+v", subject)},
			{"%#v", fmt.Sprintf("%#v", subject)},
			{"%s", fmt.Sprintf("%s", subject)},
			{"%q", fmt.Sprintf("%q", subject)},
			{"%x", fmt.Sprintf("%x", subject)},
			{"%X", fmt.Sprintf("%X", subject)},
			{"%d", fmt.Sprintf("%d", subject)},
			{"%p", fmt.Sprintf("%p", subject)},
			{"%w", fmt.Sprintf(bad, subject)},
			{"%T", fmt.Sprintf("%T", subject)},
		} {
			if strings.Contains(item[1], secret) || strings.Contains(item[1], fmt.Sprintf("%x", secret)) || strings.Contains(item[1], fmt.Sprintf("%X", secret)) {
				t.Fatalf("leaked secret (%T, %s): %q", subject, item[0], item[1])
			}
			if item[0] == "%T" && !strings.Contains(item[1], "Document") && !strings.Contains(item[1], "boxed") {
				t.Fatalf("%T output %q does not name the type", subject, item[1])
			}
		}
	}
}

// fakeLoader is a test [Loader] that records the bytes it was
// given and returns a fixed document or error. It exists so load
// tests can prove the parser sees only an already-capped buffer
// and is not called when the cap or path check fails.
type fakeLoader struct {
	// doc is the document Parse returns, or nil when err is set.
	doc *Document
	// err is the error Parse returns; nil means success.
	err error
	// calls is how many times Parse was invoked. It starts at 0
	// and only increases.
	calls int
	// last is a copy of the most recent data passed to Parse,
	// or nil if Parse has not been called. Unit: bytes.
	last []byte
}

// Parse records data and returns the fixed document or error.
//
// f is the fake whose call count and last buffer are updated.
//
// data is the already-capped buffer; it is copied into last.
//
// The result is the fixed document, which may be nil when err is set.
//
// The error result is the fixed err, or nil on a successful parse.
func (f *fakeLoader) Parse(data []byte) (*Document, error) {
	f.calls++
	f.last = append([]byte(nil), data...)
	return f.doc, f.err
}

// checkLoad reports a test failure unless err wraps want and
// loader.Parse was invoked exactly calls times.
//
// t is the running test.
//
// label names the assertion in the failure text, for example
// "LoadFile(large)".
//
// err is the error under check.
//
// want is the expected sentinel.
//
// loader is the fake whose call count is compared to calls.
//
// calls is the expected number of Parse invocations.
func checkLoad(t *testing.T, label string, err, want error, loader *fakeLoader, calls int) {
	t.Helper()
	if !errors.Is(err, want) || loader.calls != calls {
		t.Fatalf("%s err=%v want=%v calls=%d", label, err, want, loader.calls)
	}
}

// TestLoadFileAndReader checks the capped file and reader paths
// against a fake parser: a successful load hands the exact bytes
// to Parse, an oversized or refused input wraps the matching
// safeio sentinel and does not call Parse, and a nil loader or
// nil reader fails closed. An input of exactly MaxScenarioBytes
// is accepted. An oversized reader with a nil loader returns
// nil and wraps safeio.ErrTooLarge, not ErrNilLoader. A reader
// error is surfaced from ReadCapped and LoadReader. A reader
// error is returned as the same error value, not a wrapped one.
// A zero-byte file or reader reaches Parse as an empty buffer.
// Data returned with io.EOF in one Read is kept. Bytes returned
// with a non-EOF error surface as the same error value and do
// not reach Parse. A one-byte-at-a-time reader at the exact cap
// is accepted. A loader that returns a nil document with a nil
// error is refused with ErrNilDocument. A loader that returns
// a document together with an error yields a nil document and
// that same error value.
func TestLoadFileAndReader(t *testing.T) {
	t.Parallel()
	// dir is a temporary workspace used as the safeio root.
	dir := t.TempDir()
	// payload is the exact scenario bytes stored in the fixture
	// file and used as the successful reader input. Value: a
	// short marker string, well under MaxScenarioBytes.
	payload := []byte("scenario-bytes")
	// err is why the fixture file could not be written.
	if err := os.WriteFile(filepath.Join(dir, "ok.txt"), payload, 0o644); err != nil {
		t.Fatal(err)
	}
	// want is the document the fake parser returns on success.
	want := &Document{Name: "from-fake"}
	// loader is reused across cases; calls is reset before each
	// later assertion so a prior Parse cannot mask a missed call.
	loader := &fakeLoader{doc: want}
	// got is the document LoadFile returned for ok.txt.
	// err is the load error and must be nil on this path.
	got, err := LoadFile(dir, "ok.txt", loader)
	if err != nil || got != want || loader.calls != 1 || !bytes.Equal(loader.last, payload) {
		t.Fatalf("LoadFile() got=%v err=%v calls=%d last=%q", got, err, loader.calls, loader.last)
	}

	// err is why the oversized fixture could not be written.
	// The file lives in dir so a second temp root is not needed.
	if err = os.WriteFile(filepath.Join(dir, "big.txt"), bytes.Repeat([]byte("x"), int(MaxScenarioBytes)+1), 0o644); err != nil {
		t.Fatal(err)
	}
	loader.calls = 0
	// The document result is ignored because the cap must fail
	// before Parse.
	_, err = LoadFile(dir, "big.txt", loader)
	checkLoad(t, "LoadFile(large)", err, safeio.ErrTooLarge, loader, 0)

	loader.calls = 0
	// The document result is ignored because the path must be
	// refused before Parse.
	_, err = LoadFile(dir, "../escape.txt", loader)
	checkLoad(t, "LoadFile(escape)", err, safeio.ErrRefused, loader, 0)

	// The document result is ignored because a nil loader must
	// fail closed.
	_, err = LoadFile(dir, "ok.txt", nil)
	if !errors.Is(err, ErrNilLoader) {
		t.Fatalf("LoadFile(nil loader) err=%v", err)
	}

	loader.calls, loader.last = 0, nil
	got, err = LoadReader(bytes.NewReader(payload), loader)
	if err != nil || got != want || loader.calls != 1 || !bytes.Equal(loader.last, payload) {
		t.Fatalf("LoadReader() got=%v err=%v calls=%d last=%q", got, err, loader.calls, loader.last)
	}

	loader.calls = 0
	// overSrc yields one byte more than the cap, using a limited
	// zero reader so the test does not pre-allocate the payload.
	overSrc := io.LimitReader(zeroReader{}, MaxScenarioBytes+1)
	// The document result is ignored because the cap must fail
	// before Parse.
	_, err = LoadReader(overSrc, loader)
	checkLoad(t, "LoadReader(large)", err, safeio.ErrTooLarge, loader, 0)

	// The document result is ignored because a nil loader must
	// fail closed after the cap has passed.
	_, err = LoadReader(bytes.NewReader(payload), nil)
	if !errors.Is(err, ErrNilLoader) {
		t.Fatalf("LoadReader(nil loader) err=%v", err)
	}

	loader.calls = 0
	// The document result is ignored because a nil reader must
	// fail closed before Parse.
	_, err = LoadReader(nil, loader)
	checkLoad(t, "LoadReader(nil)", err, ErrNilReader, loader, 0)

	// exact is a payload of exactly MaxScenarioBytes. A file
	// and a reader of this length must pass the cap.
	exact := bytes.Repeat([]byte("x"), int(MaxScenarioBytes))
	if err = os.WriteFile(filepath.Join(dir, "exact.txt"), exact, 0o644); err != nil {
		t.Fatal(err)
	}
	loader.calls, loader.last = 0, nil
	got, err = LoadFile(dir, "exact.txt", loader)
	if err != nil || got != want || loader.calls != 1 || !bytes.Equal(loader.last, exact) {
		t.Fatalf("LoadFile(exact) got=%v err=%v calls=%d len(last)=%d", got, err, loader.calls, len(loader.last))
	}
	// capped is the ReadCapped result for an exact-cap reader.
	capped, err := ReadCapped(bytes.NewReader(exact))
	if err != nil || !bytes.Equal(capped, exact) {
		t.Fatalf("ReadCapped(exact) err=%v len=%d", err, len(capped))
	}
	loader.calls, loader.last = 0, nil
	got, err = LoadReader(bytes.NewReader(exact), loader)
	if err != nil || got != want || loader.calls != 1 || !bytes.Equal(loader.last, exact) {
		t.Fatalf("LoadReader(exact) got=%v err=%v calls=%d len(last)=%d", got, err, loader.calls, len(loader.last))
	}

	// An oversized reader with a nil loader must return a nil
	// document and wrap ErrTooLarge, not ErrNilLoader, because
	// LoadReader checks the cap first.
	got, err = LoadReader(io.LimitReader(zeroReader{}, MaxScenarioBytes+1), nil)
	if got != nil || !errors.Is(err, safeio.ErrTooLarge) || errors.Is(err, ErrNilLoader) {
		t.Fatalf("LoadReader(large, nil) got=%v err=%v", got, err)
	}

	// readErr is a distinct reader failure that must surface
	// from ReadCapped and LoadReader without calling Parse.
	readErr := errors.New("read failed")
	loader.calls = 0
	capped, err = ReadCapped(errReader{err: readErr})
	if capped != nil || !errors.Is(err, readErr) || err != readErr {
		t.Fatalf("ReadCapped(read error) data=%v err=%v", capped, err)
	}
	got, err = LoadReader(errReader{err: readErr}, loader)
	if got != nil || !errors.Is(err, readErr) || err != readErr || loader.calls != 0 {
		t.Fatalf("LoadReader(read error) got=%v err=%v calls=%d", got, err, loader.calls)
	}

	// A zero-byte file and reader must reach Parse as an empty
	// buffer (len 0). ReadCapped itself returns a non-nil empty
	// slice; the fake copies that into last with append, so last
	// is nil when the length is 0.
	if err = os.WriteFile(filepath.Join(dir, "empty.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	loader.calls, loader.last = 0, nil
	got, err = LoadFile(dir, "empty.txt", loader)
	if err != nil || got != want || loader.calls != 1 || len(loader.last) != 0 {
		t.Fatalf("LoadFile(empty) got=%v err=%v calls=%d last=%v", got, err, loader.calls, loader.last)
	}
	// empty is the ReadCapped result for a zero-byte reader.
	empty, err := ReadCapped(bytes.NewReader(nil))
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("ReadCapped(empty) data=%v err=%v", empty, err)
	}
	loader.calls, loader.last = 0, nil
	got, err = LoadReader(bytes.NewReader(nil), loader)
	if err != nil || got != want || loader.calls != 1 || len(loader.last) != 0 {
		t.Fatalf("LoadReader(empty) got=%v err=%v calls=%d last=%v", got, err, loader.calls, loader.last)
	}

	// Data returned with io.EOF in one Read must be kept.
	capped, err = ReadCapped(iotest.DataErrReader(bytes.NewReader(payload)))
	if err != nil || !bytes.Equal(capped, payload) {
		t.Fatalf("ReadCapped(data+EOF) data=%q err=%v", capped, err)
	}
	loader.calls, loader.last = 0, nil
	got, err = LoadReader(iotest.DataErrReader(bytes.NewReader(payload)), loader)
	if err != nil || got != want || loader.calls != 1 || !bytes.Equal(loader.last, payload) {
		t.Fatalf("LoadReader(data+EOF) got=%v err=%v calls=%d last=%q", got, err, loader.calls, loader.last)
	}

	// Bytes together with a non-EOF error must surface as the
	// same error value; the partial data must not reach Parse.
	readErr = errors.New("read failed after data")
	loader.calls = 0
	capped, err = ReadCapped(errReader{data: payload, err: readErr})
	if capped != nil || !errors.Is(err, readErr) || err != readErr {
		t.Fatalf("ReadCapped(data+err) data=%v err=%v", capped, err)
	}
	got, err = LoadReader(errReader{data: payload, err: readErr}, loader)
	if got != nil || !errors.Is(err, readErr) || err != readErr || loader.calls != 0 {
		t.Fatalf("LoadReader(data+err) got=%v err=%v calls=%d", got, err, loader.calls)
	}

	// A one-byte-at-a-time reader at the exact cap must be
	// accepted.
	capped, err = ReadCapped(iotest.OneByteReader(bytes.NewReader(exact)))
	if err != nil || !bytes.Equal(capped, exact) {
		t.Fatalf("ReadCapped(one-byte exact) err=%v len=%d", err, len(capped))
	}
	loader.calls, loader.last = 0, nil
	got, err = LoadReader(iotest.OneByteReader(bytes.NewReader(exact)), loader)
	if err != nil || got != want || loader.calls != 1 || !bytes.Equal(loader.last, exact) {
		t.Fatalf("LoadReader(one-byte exact) got=%v err=%v calls=%d len(last)=%d", got, err, loader.calls, len(loader.last))
	}

	// stub is a loader that returns a nil document with a nil
	// error, which must be refused as ErrNilDocument.
	stub := &fakeLoader{}
	got, err = LoadFile(dir, "ok.txt", stub)
	if got != nil || !errors.Is(err, ErrNilDocument) || stub.calls != 1 {
		t.Fatalf("LoadFile(nil doc) got=%v err=%v calls=%d", got, err, stub.calls)
	}
	stub.calls = 0
	got, err = LoadReader(bytes.NewReader(payload), stub)
	if got != nil || !errors.Is(err, ErrNilDocument) || stub.calls != 1 {
		t.Fatalf("LoadReader(nil doc) got=%v err=%v calls=%d", got, err, stub.calls)
	}

	// parseErr is a non-nil parse error that must be returned
	// unchanged, with a nil document, even when the stub also
	// returns a document.
	parseErr := errors.New("parse failed")
	// stubDoc is a non-nil document that must not be returned
	// when parseErr is set.
	stubDoc := &Document{Name: "ignored"}
	stub = &fakeLoader{doc: stubDoc, err: parseErr}
	got, err = LoadFile(dir, "ok.txt", stub)
	if got != nil || err != parseErr || stub.calls != 1 {
		t.Fatalf("LoadFile(doc+err) got=%v err=%v calls=%d", got, err, stub.calls)
	}
	stub.calls = 0
	got, err = LoadReader(bytes.NewReader(payload), stub)
	if got != nil || err != parseErr || stub.calls != 1 {
		t.Fatalf("LoadReader(doc+err) got=%v err=%v calls=%d", got, err, stub.calls)
	}
}

// zeroReader is an infinite source used to test the reader cap
// without pre-allocating a huge input slice. Read always claims to
// fill the buffer and never returns io.EOF; the caller wraps it in
// a limited reader.
type zeroReader struct{}

// Read reports that every byte of p was written.
//
// The receiver is unused: every zeroReader behaves the same.
//
// p is the destination supplied by io.ReadAll; only its length
// matters for the cap, so the contents are left untouched.
//
// The result is len(p).
//
// The error result is always nil; the limited reader decides when
// to stop.
func (zeroReader) Read(p []byte) (int, error) {
	return len(p), nil
}

// errReader is a reader whose Read returns data, if any, together
// with err. It exists so ReadCapped and LoadReader can be checked
// for a propagated read error, including when some bytes arrive
// in the same call as the error.
type errReader struct {
	// data is the bytes copied into p on every Read, or nil.
	data []byte
	// err is the error every Read returns; it must be non-nil.
	err error
}

// Read copies r.data into p and returns r.err.
//
// r is the failing reader.
//
// p is the destination for any bytes returned with the error.
//
// The result is the number of bytes copied and r.err.
func (r errReader) Read(p []byte) (int, error) {
	return copy(p, r.data), r.err
}

// TestValidateDetailsStayOneLine checks each reachable Validate
// error detail that can carry a newline or tab, so those
// characters never split a log line.
func TestValidateDetailsStayOneLine(t *testing.T) {
	t.Parallel()
	// dir is a temporary workspace holding DAR fixtures whose names carry a newline and a tab.
	dir := t.TempDir()
	// dirty is a name with a CSI sequence, a newline, and a tab.
	dirty := "a\x1b[31m\n\tb"
	// lib is the fixture directory created for the DAR rows.
	lib := filepath.Join(dir, "lib")
	// The range index is discarded because only the
	// fixture-creation error is inspected.
	// err is why that fixture (a directory, a regular
	// file, or a symlink whose name carries a newline
	// and a tab) could not be created.
	for _, err := range []error{os.MkdirAll(filepath.Join(lib, "d\n\td"), 0o755), os.WriteFile(filepath.Join(lib, "f\n\tf"), []byte("x"), 0o644), os.Symlink("f\n\tf", filepath.Join(lib, "s\n\ts"))} {
		if err != nil {
			t.Skipf("filesystem cannot hold control characters in names: %v", err)
		}
	}
	// rows pairs one document with the sentinel its detail must come from.
	rows := []struct {
		// name is the unique subtest label for the site
		// under check, for example "step id".
		name string
		// doc is the in-memory document to validate.
		doc Document
		// want is the sentinel Validate must wrap.
		want error
	}{
		{"step id", tweak(func(d *Document) { d.Steps[0].ID = dirty }), ErrInvalidStep},
		{"duplicate party", tweak(func(d *Document) { d.Parties = []string{dirty, dirty} }), ErrDuplicateParty},
		{"unknown party", tweak(func(d *Document) { d.Steps[0].ActAs = []string{dirty} }), ErrUnknownParty},
		{"invalid user", tweak(func(d *Document) { d.Steps[0].User = dirty }), ErrInvalidUser},
		{"secret key", tweak(func(d *Document) { d.Secrets = NewSecrets(map[string]string{dirty: "a#b"}) }), ErrSecretHash},
		{"backslash dar", tweak(func(d *Document) { d.DARs = []string{dirty + `\`} }), ErrInvalidDAR},
		{"dash dar", tweak(func(d *Document) { d.DARs = []string{"-" + dirty} }), ErrInvalidDAR},
		{"missing dar", tweak(func(d *Document) { d.DARs = []string{"lib/m\n\tm"} }), ErrMissingDAR},
		{"symlink dar", tweak(func(d *Document) { d.DARs = []string{"lib/s\n\ts"} }), ErrInvalidDAR},
		{"file in the middle", tweak(func(d *Document) { d.DARs = []string{"lib/f\n\tf/x.dar"} }), ErrInvalidDAR},
		{"directory leaf", tweak(func(d *Document) { d.DARs = []string{"lib/d\n\td"} }), ErrInvalidDAR},
	}
	// tc is one table row, closed over by the subtest. The range
	// index is discarded because rows are identified by tc.name.
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// err is the Validate result for this row.
			err := Validate(tc.doc, dir)
			if !errors.Is(err, tc.want) {
				t.Fatalf("Validate() error = %v, want %v", err, tc.want)
			}
			// text is the formatted error; it must not contain
			// a raw ESC, newline, or tab.
			if text := err.Error(); strings.ContainsAny(text, "\x1b\n\t") {
				t.Fatalf("error %q is not one escaped line", text)
			}
		})
	}
}
