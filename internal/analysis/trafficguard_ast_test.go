package analysis

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"

	"git.cherryon.art/cherrygit/sngvy-intel/internal/store"
	"git.cherryon.art/cherrygit/sngvy-intel/internal/trafficguardast"
)

func TestCollectASTFactsIsDeterministic(t *testing.T) {
	source := []byte("package firewall\nfunc Apply(){ run(\"iptables\", \"-F\") }\n")
	first := trafficguardast.Analyze("apply.go", source)
	second := trafficguardast.Analyze("apply.go", source)
	left, err := collectASTFacts(first)
	if err != nil {
		t.Fatal(err)
	}
	right, err := collectASTFacts(second)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != len(right) {
		t.Fatalf("fact count differs: %d != %d", len(left), len(right))
	}
	for i := range left {
		if left[i] != right[i] {
			t.Fatalf("fact %d differs: %#v != %#v", i, left[i], right[i])
		}
	}
}

func TestCollectASTFactsIncludesSymbolsCallsAndEdges(t *testing.T) {
	result := trafficguardast.Analyze("apply.go", []byte("package p\nfunc Apply(){ run(\"ipset\", \"destroy\") }\n"))
	facts, err := collectASTFacts(result)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, fact := range facts {
		seen[fact.kind] = true
	}
	for _, kind := range []string{"symbol", "call", "call_edge"} {
		if !seen[kind] {
			t.Errorf("missing fact kind %q", kind)
		}
	}
}

func TestAnalyzeTrafficGuardASTComparisonUsesPinnedBlobsAndIsIdempotent(t *testing.T) {
	s, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if _, err := s.DB.ExecContext(ctx, `
INSERT INTO repositories(id,owner,name,branch,profile) VALUES
 (1,'dotX12','traffic-guard','main','source'),
 (2,'sngvy','traffic-guard','main','source');`); err != nil {
		t.Fatal(err)
	}
	upstream := []byte("package main\nfunc Start(){ run(\"iptables\", \"-A\", \"INPUT\") }\n")
	fork := []byte("package main\nfunc Start(){ run(\"iptables\", \"-A\", \"INPUT\") }\nfunc Extra(){ run(\"ipset\", \"destroy\") }\n")
	gitBlobSHA := func(body []byte) string {
		h := sha1.New()
		_, _ = fmt.Fprintf(h, "blob %d\x00", len(body))
		_, _ = h.Write(body)
		return hex.EncodeToString(h.Sum(nil))
	}
	insertBlob := func(body []byte) string {
		t.Helper()
		digest := sha256.Sum256(body)
		sha := gitBlobSHA(body)
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO content_blobs(git_blob_sha,content,content_encoding,content_sha256,size,created_at) VALUES(?,?,'utf-8',?,?, '2026-12-03T00:00:00Z')`, sha, string(body), hex.EncodeToString(digest[:]), len(body)); err != nil {
			t.Fatal(err)
		}
		return sha
	}
	upSHA := insertBlob(upstream)
	forkSHA := insertBlob(fork)
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO repository_comparisons(upstream_repository_id,upstream_commit_sha,fork_repository_id,fork_commit_sha,path,status,upstream_blob_sha,fork_blob_sha,compared_at) VALUES(1,'up-commit',2,'fork-commit','cmd/main.go','modified',?,?,'2026-12-03T00:00:00Z')`, upSHA, forkSHA); err != nil {
		t.Fatal(err)
	}
	results, err := AnalyzeTrafficGuardASTComparison(ctx, s.DB)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].ComparedPaths != 1 || results[0].ParsedFiles != 2 {
		t.Fatalf("unexpected AST result: %#v", results)
	}
	var files, facts, deltas int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM traffic_guard_ast_files`).Scan(&files); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM traffic_guard_ast_facts`).Scan(&facts); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM traffic_guard_ast_deltas`).Scan(&deltas); err != nil {
		t.Fatal(err)
	}
	if files != 2 || facts == 0 || deltas == 0 {
		t.Fatalf("facts were not persisted: files=%d facts=%d deltas=%d", files, facts, deltas)
	}
	var forkOnly int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM traffic_guard_ast_deltas WHERE delta='added_in_fork' AND identity LIKE 'Extra%'`).Scan(&forkOnly); err != nil {
		t.Fatal(err)
	}
	if forkOnly == 0 {
		t.Fatal("fork-only AST symbol was not detected")
	}
	if _, err := AnalyzeTrafficGuardASTComparison(ctx, s.DB); err != nil {
		t.Fatal(err)
	}
	var filesAfter, factsAfter, deltasAfter int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM traffic_guard_ast_files`).Scan(&filesAfter); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM traffic_guard_ast_facts`).Scan(&factsAfter); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM traffic_guard_ast_deltas`).Scan(&deltasAfter); err != nil {
		t.Fatal(err)
	}
	if filesAfter != files || factsAfter != facts || deltasAfter != deltas {
		t.Fatalf("re-run was not idempotent: before=%d/%d/%d after=%d/%d/%d", files, facts, deltas, filesAfter, factsAfter, deltasAfter)
	}
}

func TestAnalyzeTrafficGuardASTDoesNotEmitDeltasForPartialParse(t *testing.T) {
	s, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if _, err := s.DB.ExecContext(ctx, `
INSERT INTO repositories(id,owner,name,branch,profile) VALUES
 (1,'dotX12','traffic-guard','main','source'),
 (2,'sngvy','traffic-guard','main','source');`); err != nil {
		t.Fatal(err)
	}
	gitBlobSHA := func(body []byte) string {
		h := sha1.New()
		_, _ = fmt.Fprintf(h, "blob %d\x00", len(body))
		_, _ = h.Write(body)
		return hex.EncodeToString(h.Sum(nil))
	}
	insertBlob := func(body []byte) string {
		t.Helper()
		digest := sha256.Sum256(body)
		sha := gitBlobSHA(body)
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO content_blobs(git_blob_sha,content,content_encoding,content_sha256,size,created_at) VALUES(?,?,'utf-8',?,?, '2026-12-03T00:00:00Z')`, sha, string(body), hex.EncodeToString(digest[:]), len(body)); err != nil {
			t.Fatal(err)
		}
		return sha
	}
	upSHA := insertBlob([]byte("package p\nfunc Present() {}\n"))
	forkSHA := insertBlob([]byte("package p\nfunc Broken( {\n"))
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO repository_comparisons(upstream_repository_id,upstream_commit_sha,fork_repository_id,fork_commit_sha,path,status,upstream_blob_sha,fork_blob_sha,compared_at) VALUES(1,'up',2,'fork','main.go','modified',?,?,'2026-12-03T00:00:00Z')`, upSHA, forkSHA); err != nil {
		t.Fatal(err)
	}
	results, err := AnalyzeTrafficGuardASTComparison(ctx, s.DB)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].PartialFiles != 1 {
		t.Fatalf("expected one partial parse, got %#v", results)
	}
	var deltas int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM traffic_guard_ast_deltas`).Scan(&deltas); err != nil {
		t.Fatal(err)
	}
	if deltas != 0 {
		t.Fatalf("partial AST must not create confirmed deltas; got %d", deltas)
	}
}

func TestReadASTBlobRejectsTamperedStoredContent(t *testing.T) {
	s, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	body := []byte("package p\nfunc Safe() {}\n")
	gitHash := sha1.New()
	_, _ = fmt.Fprintf(gitHash, "blob %d\x00", len(body))
	_, _ = gitHash.Write(body)
	gitSHA := hex.EncodeToString(gitHash.Sum(nil))
	digest := sha256.Sum256(body)
	if _, err := s.DB.Exec(`INSERT INTO content_blobs(git_blob_sha,content,content_encoding,content_sha256,size,created_at) VALUES(?,?,'utf-8',?,?, '2026-12-03T00:00:00Z')`, gitSHA, "package p\nfunc Tampered() {}\n", hex.EncodeToString(digest[:]), len(body)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readASTBlob(context.Background(), s.DB, gitSHA); err == nil {
		t.Fatal("tampered stored content must fail Git object verification")
	}
}
