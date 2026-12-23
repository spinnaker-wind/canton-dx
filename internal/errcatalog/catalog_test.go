// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package errcatalog

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// pinnedCodes is the explicit list of the 10 codes product v0.1.0 ships
// (M3-X3). It is written out by hand on purpose: the tests below compare
// the loaded catalog with this list, they do not build it from the
// catalog, so deleting or renaming an entry fails a test.
var pinnedCodes = []string{
	"UNAUTHENTICATED",
	"PERMISSION_DENIED",
	"DAML_AUTHORIZATION_ERROR",
	"CONTRACT_NOT_FOUND",
	"LOCAL_VERDICT_LOCKED_CONTRACTS",
	"CONTRACT_NOT_ACTIVE",
	"TEMPLATE_PRECONDITION_VIOLATED",
	"UNHANDLED_EXCEPTION",
	"PACKAGE_SELECTION_FAILED",
	"PACKAGE_NOT_FOUND",
}

// loadEmbedded fails the test if the embedded catalog does not load.
func loadEmbedded(t *testing.T) *Catalog {
	t.Helper()
	c, err := Embedded()
	if err != nil {
		t.Fatalf("Embedded: %v", err)
	}
	return c
}

// TestEmbeddedCatalog pins the count and the exact set of codes, and
// checks every entry's required text is present and printable.
func TestEmbeddedCatalog(t *testing.T) {
	c := loadEmbedded(t)
	if c.Len() < 10 {
		t.Fatalf("catalog has %d entries, want at least 10", c.Len())
	}
	if c.Len() != 10 || len(pinnedCodes) != 10 {
		t.Fatalf("catalog has %d entries and the pinned list %d, want 10 each", c.Len(), len(pinnedCodes))
	}
	got := c.Codes()
	slices.Sort(got)
	want := slices.Clone(pinnedCodes)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("catalog codes %v differ from the pinned list %v", got, want)
	}
	seen := map[string]bool{}
	for _, e := range c.Entries() {
		if seen[e.Code] {
			t.Errorf("%s appears twice", e.Code)
		}
		seen[e.Code] = true
		for name, s := range map[string]string{
			"code": e.Code, "summary": e.Summary, "cause": e.Cause,
			"docs_url": e.DocsURL, "source_url": e.SourceURL, "canton_category": e.CantonCategory,
			"grpc_status": e.GRPCStatus, "category": string(e.Category),
		} {
			if s == "" {
				t.Errorf("%s: %s is empty", e.Code, name)
			}
		}
		if len(e.Remediation) == 0 {
			t.Errorf("%s: no remediation", e.Code)
		}
		all := append([]string{e.Code, e.Summary, e.Cause, e.DocsURL, e.SourceURL}, e.Remediation...)
		all = append(all, e.Signals...)
		all = append(all, e.Corpus...)
		for _, s := range all {
			for i := 0; i < len(s); i++ {
				if s[i] < 0x20 || s[i] > 0x7e {
					t.Fatalf("%s: byte 0x%02x outside printable ASCII in %q", e.Code, s[i], s)
				}
			}
		}
	}
}

// TestEmbeddedIsShared checks that Embedded parses once and that the
// copies handed out cannot change the catalog.
func TestEmbeddedIsShared(t *testing.T) {
	a, b := loadEmbedded(t), loadEmbedded(t)
	if a != b {
		t.Error("Embedded returned two different catalogs")
	}
	e, ok := a.Lookup("CONTRACT_NOT_FOUND")
	if !ok {
		t.Fatal("CONTRACT_NOT_FOUND missing")
	}
	e.Remediation[0] = "tampered"
	e.Signals[0] = "tampered"
	e.Corpus[0] = "tampered"
	all := a.Entries()
	all[0].Remediation = nil
	again, _ := a.Lookup("CONTRACT_NOT_FOUND")
	if again.Remediation[0] == "tampered" || again.Signals[0] == "tampered" || again.Corpus[0] == "tampered" {
		t.Error("a returned Entry shares memory with the catalog")
	}
	if len(a.Entries()[0].Remediation) == 0 {
		t.Error("Entries returned shared memory")
	}
}

// TestRootMirrorIsByteIdentical is the anti-drift test: SPEC section 14's
// errors/catalog.yaml must equal the embedded copy byte for byte.
func TestRootMirrorIsByteIdentical(t *testing.T) {
	root, err := os.ReadFile(filepath.Join("..", "..", "errors", "catalog.yaml"))
	if err != nil {
		t.Fatalf("read errors/catalog.yaml: %v", err)
	}
	if !bytes.Equal(root, embeddedYAML) {
		t.Fatal("errors/catalog.yaml and internal/errcatalog/catalog.yaml differ; edit one and copy it over the other")
	}
	if len(root) > MaxCatalogBytes {
		t.Fatalf("catalog is %d bytes, over the %d byte cap", len(root), MaxCatalogBytes)
	}
}

// TestCorpusRefsExist checks every corpus name an entry cites is a real
// directory under corpus/.
func TestCorpusRefsExist(t *testing.T) {
	cited := 0
	for _, e := range loadEmbedded(t).Entries() {
		for _, name := range e.Corpus {
			cited++
			info, err := os.Stat(filepath.Join("..", "..", "corpus", name))
			if err != nil || !info.IsDir() {
				t.Errorf("%s cites corpus/%s, which is not a directory: %v", e.Code, name, err)
			}
		}
	}
	if cited == 0 {
		t.Error("no entry cites a corpus case; CONTRACT_NOT_FOUND must cite c05-divulgence")
	}
	e, _ := loadEmbedded(t).Lookup("CONTRACT_NOT_FOUND")
	if !slices.Contains(e.Corpus, "c05-divulgence") {
		t.Errorf("CONTRACT_NOT_FOUND corpus = %v, want c05-divulgence", e.Corpus)
	}
}

// TestEntryTagsMatchLoaderKeys keeps the yaml tags of Entry and the node
// pass's key list (entryFields) in step: a key in one and not the other
// would be accepted by one stage and refused by the other.
func TestEntryTagsMatchLoaderKeys(t *testing.T) {
	var tags []string
	typ := reflect.TypeOf(Entry{})
	for i := 0; i < typ.NumField(); i++ {
		tags = append(tags, typ.Field(i).Tag.Get("yaml"))
	}
	var keys []string
	for k := range entryFields {
		keys = append(keys, k)
	}
	slices.Sort(tags)
	slices.Sort(keys)
	if !slices.Equal(tags, keys) {
		t.Errorf("Entry yaml tags %v differ from entryFields %v", tags, keys)
	}
	for _, r := range requiredFields {
		if _, ok := entryFields[r]; !ok {
			t.Errorf("required field %q is not an entry field", r)
		}
	}
}

// jsCantonError is the JSON Ledger API error body (openapi.yaml schema
// JsCantonError of the pinned Canton release). The test decodes with
// DisallowUnknownFields so a fixture cannot drift from the schema.
type jsCantonError struct {
	Code           string            `json:"code"`
	Cause          string            `json:"cause"`
	CorrelationID  *string           `json:"correlationId"`
	TraceID        *string           `json:"traceId"`
	Context        map[string]string `json:"context"`
	Resources      [][]string        `json:"resources"`
	ErrorCategory  int               `json:"errorCategory"`
	GRPCCodeValue  int               `json:"grpcCodeValue"`
	RetryInfo      *string           `json:"retryInfo"`
	DefiniteAnswer *bool             `json:"definiteAnswer"`
}

// grpcNumbers maps the gRPC status names used by the catalog to the
// numbers JsCantonError.grpcCodeValue carries (google.rpc.Code).
var grpcNumbers = map[string]int{
	"ABORTED": 10, "FAILED_PRECONDITION": 9, "INVALID_ARGUMENT": 3,
	"NOT_FOUND": 5, "PERMISSION_DENIED": 7, "UNAUTHENTICATED": 16,
}

// fixtures holds one hand-labelled JsCantonError body per pinned code. The
// shape is the JsCantonError schema. They are written by hand, not captured
// from a live ledger: the cause text is the text in the Canton source or
// documentation where those give one (UNAUTHENTICATED and PERMISSION_DENIED
// are redacted by Canton, so their cause is the generic redaction text),
// and an illustrative sentence otherwise, so matching in those cases relies
// on the code, never on the sentence. correlationId and contract ids are
// made up.
var fixtures = map[string]string{
	"UNAUTHENTICATED":                `{"code":"UNAUTHENTICATED","cause":"An error occurred. Please contact the operator.","correlationId":"c0ffee00","traceId":null,"context":{"category":"6","definite_answer":"false"},"resources":[],"errorCategory":6,"grpcCodeValue":16,"retryInfo":null,"definiteAnswer":false}`,
	"PERMISSION_DENIED":              `{"code":"PERMISSION_DENIED","cause":"An error occurred. Please contact the operator.","correlationId":"c0ffee01","traceId":null,"context":{"category":"7","definite_answer":"false"},"resources":[],"errorCategory":7,"grpcCodeValue":7,"retryInfo":null,"definiteAnswer":false}`,
	"DAML_AUTHORIZATION_ERROR":       `{"code":"DAML_AUTHORIZATION_ERROR","cause":"Interpretation error: Error: node NodeId(0) (aaaa:Iou:Iou) requires authorizers Bank::1220aa, but only Alice::1220bb were given","correlationId":"c0ffee02","traceId":null,"context":{"category":"8"},"resources":[],"errorCategory":8,"grpcCodeValue":3,"retryInfo":null,"definiteAnswer":true}`,
	"CONTRACT_NOT_FOUND":             `{"code":"CONTRACT_NOT_FOUND","cause":"Contract could not be found with id 00aabbccddeeff00112233445566778899aabbccddeeff00112233445566778899","correlationId":"c0ffee03","traceId":null,"context":{"category":"11"},"resources":[["CONTRACT_ID","00aabbccddeeff00112233445566778899aabbccddeeff00112233445566778899"]],"errorCategory":11,"grpcCodeValue":5,"retryInfo":null,"definiteAnswer":true}`,
	"LOCAL_VERDICT_LOCKED_CONTRACTS": `{"code":"LOCAL_VERDICT_LOCKED_CONTRACTS","cause":"Rejected transaction is referring to locked contracts 00aabbccddeeff00112233445566778899aabbccddeeff00112233445566778899","correlationId":"c0ffee04","traceId":null,"context":{"category":"2"},"resources":[["CONTRACT_ID","00aabbccddeeff00112233445566778899aabbccddeeff00112233445566778899"]],"errorCategory":2,"grpcCodeValue":10,"retryInfo":"1 second","definiteAnswer":false}`,
	"CONTRACT_NOT_ACTIVE":            `{"code":"CONTRACT_NOT_ACTIVE","cause":"Interpretation error: the contract was already archived earlier in this transaction (illustrative text)","correlationId":"c0ffee05","traceId":null,"context":{"category":"11"},"resources":[["TEMPLATE_ID","aaaa:Iou:Iou"],["CONTRACT_ID","00aabbccddeeff00112233445566778899aabbccddeeff00112233445566778899"]],"errorCategory":11,"grpcCodeValue":5,"retryInfo":null,"definiteAnswer":true}`,
	"TEMPLATE_PRECONDITION_VIOLATED": `{"code":"TEMPLATE_PRECONDITION_VIOLATED","cause":"Template precondition violated: Iou:Iou (illustrative detail)","correlationId":"c0ffee06","traceId":null,"context":{"category":"8"},"resources":[],"errorCategory":8,"grpcCodeValue":3,"retryInfo":null,"definiteAnswer":true}`,
	"UNHANDLED_EXCEPTION":            `{"code":"UNHANDLED_EXCEPTION","cause":"Interpretation error: an exception was thrown and not caught (illustrative text)","correlationId":"c0ffee07","traceId":null,"context":{"category":"9"},"resources":[],"errorCategory":9,"grpcCodeValue":9,"retryInfo":null,"definiteAnswer":true}`,
	"PACKAGE_SELECTION_FAILED":       `{"code":"PACKAGE_SELECTION_FAILED","cause":"No valid package selection exists for the submitters and informees (illustrative text)","correlationId":"c0ffee08","traceId":null,"context":{"category":"9"},"resources":[],"errorCategory":9,"grpcCodeValue":9,"retryInfo":null,"definiteAnswer":true}`,
	"PACKAGE_NOT_FOUND":              `{"code":"PACKAGE_NOT_FOUND","cause":"Could not find package.","correlationId":"c0ffee09","traceId":null,"context":{"category":"11"},"resources":[["PACKAGE","aaaabbbbccccddddeeeeffff00001111222233334444555566667777"]],"errorCategory":11,"grpcCodeValue":5,"retryInfo":null,"definiteAnswer":true}`,
}

// TestEveryEntryHasAFixture is one test per pinned code (M3-X3): a
// hand-labelled JsCantonError is decoded strictly, looked up by its code,
// matched as raw JSON text, and its Canton category id and gRPC number are
// compared with the entry. The fixture list is keyed by the pinned list,
// not by the catalog.
func TestEveryEntryHasAFixture(t *testing.T) {
	c := loadEmbedded(t)
	if len(fixtures) != len(pinnedCodes) {
		t.Fatalf("%d fixtures for %d pinned codes", len(fixtures), len(pinnedCodes))
	}
	for _, code := range pinnedCodes {
		t.Run(code, func(t *testing.T) {
			raw, ok := fixtures[code]
			if !ok {
				t.Fatal("no fixture")
			}
			dec := json.NewDecoder(strings.NewReader(raw))
			dec.DisallowUnknownFields()
			var f jsCantonError
			if err := dec.Decode(&f); err != nil {
				t.Fatalf("fixture is not a JsCantonError: %v", err)
			}
			if f.Code != code {
				t.Fatalf("fixture code %q, want %q", f.Code, code)
			}
			e, found := c.Lookup(f.Code)
			if !found {
				t.Fatal("Lookup: not found")
			}
			if e.CantonCategoryID != f.ErrorCategory {
				t.Errorf("canton_category_id %d, fixture errorCategory %d", e.CantonCategoryID, f.ErrorCategory)
			}
			if grpcNumbers[e.GRPCStatus] != f.GRPCCodeValue {
				t.Errorf("grpc_status %s = %d, fixture grpcCodeValue %d", e.GRPCStatus, grpcNumbers[e.GRPCStatus], f.GRPCCodeValue)
			}
			m, found, err := c.Match(raw)
			if err != nil || !found || m.Entry.Code != code || m.Kind != MatchCode {
				t.Errorf("Match(raw JSON) = %v %v %v, want code match for %s", m.Entry.Code, found, err, code)
			}
		})
	}
}
