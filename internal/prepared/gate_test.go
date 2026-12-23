// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package prepared

// gate_test.go: the generated-code import grep gate (#68 section 4, P-7, C-10) with failing
// twins, plus source checks that the decoder never uses protojson, prototext or DiscardUnknown.

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const modPrefix = "github.com/spinnaker-wind/canton-dx/"

// generatedStdlib: the standard-library packages protoc-gen-go v1.36.12 itself emits imports for.
var generatedStdlib = map[string]bool{"reflect": true, "sync": true, "unsafe": true}

// importGate returns an error string for a generated file that imports anything other than
// google.golang.org/protobuf/... or this module, or that mentions grpc or genproto at all.
func importGate(name string, src []byte) string {
	if strings.Contains(string(src), "grpc") || strings.Contains(string(src), "genproto") {
		return name + ": mentions grpc or genproto"
	}
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ImportsOnly)
	if err != nil {
		return name + ": " + err.Error()
	}
	for _, im := range f.Imports {
		p, _ := strconv.Unquote(im.Path.Value)
		if !strings.HasPrefix(p, "google.golang.org/protobuf/") && !strings.HasPrefix(p, modPrefix) && !generatedStdlib[p] {
			return name + ": forbidden import " + p
		}
	}
	return ""
}

func TestGeneratedImportGate(t *testing.T) {
	n := 0
	err := filepath.WalkDir("pb", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(p, ".pb.go") {
			t.Errorf("non-generated file in pb/: %s", p)
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		n++
		if msg := importGate(p, b); msg != "" {
			t.Error(msg)
		}
		s := string(b)
		if !strings.Contains(s, "// \tprotoc-gen-go v1.36.12\n// \tbuf           v1.75.0\n") {
			t.Errorf("%s: header lacks protoc-gen-go v1.36.12 and buf v1.75.0", p)
		}
		if strings.Contains(s, "service ") && strings.Contains(s, "grpc") {
			t.Errorf("%s: service code", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n != 4 {
		t.Fatalf("pb/ has %d .pb.go files, want 4 (one per vendored proto)", n)
	}
}

func TestImportGateFailingTwins(t *testing.T) {
	for _, src := range []string{
		"package x\nimport _ \"google.golang.org/genproto/googleapis/rpc/status\"\n",
		"package x\nimport _ \"google.golang.org/grpc\"\n",
		"package x\nimport _ \"github.com/golang/protobuf/proto\"\n",
		"package x\nimport _ \"net/http\"\n",
	} {
		if importGate("twin.pb.go", []byte(src)) == "" {
			t.Errorf("gate accepted %q", src)
		}
	}
	if msg := importGate("ok.pb.go", []byte("package x\nimport _ \"google.golang.org/protobuf/proto\"\n")); msg != "" {
		t.Errorf("gate rejected a clean file: %s", msg)
	}
}

// The hand-written decoder sources: binary Unmarshal only (#68 section 3).
func TestDecoderSourceRules(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	bad := []string{"protojson", "prototext", "DiscardUnknown", "GOLANG_PROTOBUF_REGISTRATION_CONFLICT", "GOPROTODEBUG", "github.com/golang/protobuf", "protocmp", "recover()"}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range bad {
			if strings.Contains(string(b), w) {
				t.Errorf("%s contains %q", f, w)
			}
		}
	}
	b, _ := os.ReadFile("decode.go")
	if !strings.Contains(string(b), "proto.UnmarshalOptions{RecursionLimit: RecursionLimit}") || RecursionLimit > 100 {
		t.Error("decoder must use proto.UnmarshalOptions with RecursionLimit <= 100")
	}
}
