// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package ledger

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestConnectedSynchronizer pins the one-synchronizer rule and that the
// party travels URL-encoded in the query, never in the path.
func TestConnectedSynchronizer(t *testing.T) {
	for _, tc := range []struct {
		body string
		want string
		ok   bool
	}{
		{"{\"connectedSynchronizers\":[{\"synchronizerAlias\":\"local\",\"synchronizerId\":\"sandbox::1220ab\"}]}", "sandbox::1220ab", true},
		{"{\"connectedSynchronizers\":[{\"synchronizerId\":\"a::1\"},{\"synchronizerId\":\"a::1\"}]}", "a::1", true},
		{"{\"connectedSynchronizers\":[]}", "", false},
		{"{\"connectedSynchronizers\":[{\"synchronizerId\":\"a::1\"},{\"synchronizerId\":\"b::2\"}]}", "", false},
		{"{\"connectedSynchronizers\":[{\"synchronizerId\":\"\"}]}", "", false},
		{"not json", "", false},
	} {
		var gotQuery, gotPath string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotQuery, gotPath = r.URL.RawQuery, r.URL.Path
			_, _ = w.Write([]byte(tc.body))
		}))
		c, err := New(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		got, err := c.ConnectedSynchronizer(context.Background(), "Alice::12 20&x=1")
		srv.Close()
		if tc.ok && (err != nil || got != tc.want) || !tc.ok && err == nil {
			t.Errorf("%s: got %q, %v", tc.body, got, err)
		}
		if gotPath != "/v2/state/connected-synchronizers" || gotQuery != "party=Alice%3A%3A12+20%26x%3D1" {
			t.Errorf("request path %q query %q", gotPath, gotQuery)
		}
	}
	c, _ := New("http://127.0.0.1:1")
	if _, err := c.ConnectedSynchronizer(context.Background(), "a\nb"); err == nil {
		t.Error("control character in party accepted")
	}
}
