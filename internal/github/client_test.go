package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCommitsUsesConfiguredBranchAndBearerToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/project/commits" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.URL.Query().Get("sha") != "stable" {
			t.Fatalf("unexpected branch: %s", r.URL.Query().Get("sha"))
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatal("missing bearer token")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"sha":"abc123","commit":{"message":"initial","author":{"name":"tester","date":"2026-01-01T00:00:00Z"}}}]`))
	}))
	defer srv.Close()
	c := New(srv.URL, "test-token", time.Second)
	commits, err := c.Commits(context.Background(), "acme", "project", "stable", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 1 || commits[0].SHA != "abc123" {
		t.Fatalf("unexpected commits: %#v", commits)
	}
}

func TestCommitsPageUsesPaginationParameters(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("page"); got != "3" {
			t.Fatalf("page=%q, want 3", got)
		}
		if got := r.URL.Query().Get("per_page"); got != "50" {
			t.Fatalf("per_page=%q, want 50", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	c := New(srv.URL, "", time.Second)
	if _, err := c.CommitsPage(context.Background(), "acme", "project", "main", 50, 3); err != nil {
		t.Fatal(err)
	}
}

func TestGitBlobEndpointDecodesResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/project/git/blobs/deadbeef" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sha":"deadbeef","size":3,"encoding":"base64","content":"AAEC"}`))
	}))
	defer srv.Close()
	c := New(srv.URL, "", time.Second)
	blob, err := c.Blob(context.Background(), "acme", "project", "deadbeef")
	if err != nil {
		t.Fatal(err)
	}
	if blob.Encoding != "base64" || blob.Content != "AAEC" || blob.Size != 3 {
		t.Fatalf("unexpected blob: %#v", blob)
	}
}
