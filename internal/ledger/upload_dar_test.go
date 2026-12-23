// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package ledger

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUploadDARPostsOctetStream(t *testing.T) {
	t.Parallel()
	var gotPath, gotQuery, gotType string
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery, gotType = r.URL.Path, r.URL.RawQuery, r.Header.Get("Content-Type")
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	dar := []byte("PK\x03\x04dar-bytes")
	if err := c.UploadDAR(context.Background(), dar); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/v2/dars" {
		t.Fatalf("path=%q", gotPath)
	}
	if gotQuery != "vetAllPackages=true" {
		t.Fatalf("query=%q", gotQuery)
	}
	if gotType != "application/octet-stream" {
		t.Fatalf("content-type=%q", gotType)
	}
	if !bytes.Equal(gotBody, dar) {
		t.Fatalf("body=%q", gotBody)
	}
}

func TestUploadDARRejectsEmpty(t *testing.T) {
	t.Parallel()
	c, err := New("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	err = c.UploadDAR(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "empty payload") {
		t.Fatalf("err=%v", err)
	}
	err = c.UploadDAR(context.Background(), []byte{})
	if err == nil || !strings.Contains(err.Error(), "empty payload") {
		t.Fatalf("empty slice err=%v", err)
	}
}

func TestUploadDARHTTPErrorDoesNotLeakBody(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"cause":"secret-token-should-not-leak"}`))
	}))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	err = c.UploadDAR(context.Background(), []byte("PK"))
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "secret-token-should-not-leak") {
		t.Fatalf("leaked body: %v", err)
	}
}
