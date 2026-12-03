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

func TestTreeFallsBackToNonRecursiveSubtreeWalk(t *testing.T) {
	var recursiveCalls, nonRecursiveCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/project/git/trees/root" &&
			r.URL.Path != "/repos/acme/project/git/trees/subtree" {
			t.Fatalf("unexpected tree path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("recursive") == "1" {
			recursiveCalls++
			_, _ = w.Write([]byte(`{"sha":"root","truncated":true,"tree":[{"path":"partial.txt","type":"blob","sha":"partial"}]}`))
			return
		}
		nonRecursiveCalls++
		switch r.URL.Path {
		case "/repos/acme/project/git/trees/root":
			_, _ = w.Write([]byte(`{"sha":"root","truncated":false,"tree":[{"path":"README.md","type":"blob","sha":"readme"},{"path":"internal","type":"tree","sha":"subtree"}]}`))
		case "/repos/acme/project/git/trees/subtree":
			_, _ = w.Write([]byte(`{"sha":"subtree","truncated":false,"tree":[{"path":"main.go","type":"blob","sha":"main"}]}`))
		}
	}))
	defer srv.Close()

	client := New(srv.URL, "", time.Second)
	tree, err := client.Tree(context.Background(), "acme", "project", "root")
	if err != nil {
		t.Fatal(err)
	}
	if tree.Truncated {
		t.Fatal("fallback tree must be complete")
	}
	if recursiveCalls != 1 || nonRecursiveCalls != 2 {
		t.Fatalf("calls recursive=%d non-recursive=%d", recursiveCalls, nonRecursiveCalls)
	}
	if len(tree.Tree) != 2 {
		t.Fatalf("got %d entries, want 2: %#v", len(tree.Tree), tree.Tree)
	}
	paths := map[string]bool{}
	for _, entry := range tree.Tree {
		paths[entry.Path] = true
	}
	if !paths["README.md"] || !paths["internal/main.go"] || paths["partial.txt"] {
		t.Fatalf("fallback returned wrong paths: %#v", paths)
	}
}

func TestTreeFallbackPreservesSharedSubtreeAtDifferentPaths(t *testing.T) {
	calls := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("recursive") == "1" {
			_, _ = w.Write([]byte(`{"sha":"root","truncated":true,"tree":[]}`))
			return
		}
		calls[r.URL.Path]++
		switch r.URL.Path {
		case "/repos/acme/project/git/trees/root":
			_, _ = w.Write([]byte(`{"sha":"root","tree":[{"path":"one","type":"tree","sha":"same"},{"path":"two","type":"tree","sha":"same"}]}`))
		case "/repos/acme/project/git/trees/same":
			_, _ = w.Write([]byte(`{"sha":"same","tree":[{"path":"file.txt","type":"blob","sha":"blob"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := New(srv.URL, "", time.Second)
	tree, err := client.Tree(context.Background(), "acme", "project", "root")
	if err != nil {
		t.Fatal(err)
	}
	paths := map[string]bool{}
	for _, entry := range tree.Tree {
		paths[entry.Path] = true
	}
	if len(paths) != 2 || !paths["one/file.txt"] || !paths["two/file.txt"] {
		t.Fatalf("shared subtree paths lost: %#v", paths)
	}
	if calls["/repos/acme/project/git/trees/same"] != 2 {
		t.Fatalf("shared subtree should be resolved per path, calls=%d", calls["/repos/acme/project/git/trees/same"])
	}
}
