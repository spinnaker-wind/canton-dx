// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package scenario

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
)

// errStopAfterUpload is returned by darSpy.UploadDAR so RunWith ends
// right after the upload step, before it allocates a party.
var errStopAfterUpload = errors.New("stop after upload")

// darSpy is a runner.Ledger and runner.DARUploader in one. It
// records each uploaded DAR and then stops the run, so a test sees
// exactly the bytes RunWith was about to send.
type darSpy struct {
	// uploads holds each uploaded DAR's bytes, in call order.
	uploads []string
}

// UploadDAR records dar and returns errStopAfterUpload.
//
// The context is unused. dar is the bytes RunWith would send.
func (s *darSpy) UploadDAR(_ context.Context, dar []byte) error {
	s.uploads = append(s.uploads, string(dar))
	return errStopAfterUpload
}

// AllocateParty must not be reached: the run stops at the upload.
func (*darSpy) AllocateParty(context.Context, string) (string, error) {
	return "", errors.New("unexpected AllocateParty")
}

// SubmitAndWait must not be reached: the run stops at the upload.
func (*darSpy) SubmitAndWait(context.Context, ledger.SubmitRequest) (*ledger.Update, error) {
	return nil, errors.New("unexpected SubmitAndWait")
}

// TestToRunnerWithDARsCarriesBytesNotPaths checks that
// ToRunnerWithDARs puts the bytes on runner.Scenario.DARData in
// order and leaves the path list empty, and that ToRunner still
// carries neither. It matters because a runner given a path could
// open it again, which is the window ReadDARs detects, within its limits.
func TestToRunnerWithDARsCarriesBytesNotPaths(t *testing.T) {
	// doc lists a DAR path; dars is what ReadDARs would return.
	doc := baseDoc()
	doc.DARs = []string{"lib/app.dar", "b.dar"}
	dars := []DAR{{Path: "lib/app.dar", Data: []byte("one")}, {Path: "b.dar", Data: []byte("two")}}
	// sc is the runner scenario built with the bytes.
	sc := doc.ToRunnerWithDARs(dars)
	if !reflect.DeepEqual(sc.DARData, [][]byte{[]byte("one"), []byte("two")}) || len(sc.DARs) != 0 || sc.Name != "demo" || len(sc.Steps) != 1 {
		t.Errorf("ToRunnerWithDARs = DARData %q, DARs %q, name %q, %d steps; want the two byte slices, no paths, and ToRunner's other fields", sc.DARData, sc.DARs, sc.Name, len(sc.Steps))
	}
	if plain := doc.ToRunner(); len(plain.DARData) != 0 || len(plain.DARs) != 0 {
		t.Errorf("ToRunner = DARData %q, DARs %q; want neither", plain.DARData, plain.DARs)
	}
}

// TestReadDARsBytesSurviveOverwriteBeforeUpload is the end-to-end
// pin. ReadDARs reads a file, the file is then overwritten on disk,
// and RunWith still uploads the original bytes. It fails if the
// runner (or ToRunnerWithDARs) goes back to the path.
func TestReadDARsBytesSurviveOverwriteBeforeUpload(t *testing.T) {
	// dir holds lib/app.dar; doc lists it.
	dir := darWorkspace(t)
	doc := baseDoc()
	doc.DARs = []string{"lib/app.dar"}
	// dars is read once, before the overwrite.
	dars, err := ReadDARs(doc, dir)
	if err != nil {
		t.Fatalf("ReadDARs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lib", "app.dar"), []byte("overwritten-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	// spy records what RunWith uploads; Workspace is set so a path
	// read, if one happened, would find the overwritten file.
	spy := &darSpy{}
	_, err = runner.RunWith(context.Background(), spy, doc.ToRunnerWithDARs(dars), runner.Deps{AdminUserID: "admin", Workspace: dir, Uploader: spy})
	if !errors.Is(err, errStopAfterUpload) || !reflect.DeepEqual(spy.uploads, []string{"original-bytes"}) {
		t.Errorf("RunWith = err %v, uploads %q; want errStopAfterUpload and [original-bytes]", err, spy.uploads)
	}
}
