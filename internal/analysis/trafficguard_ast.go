package analysis

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"git.cherryon.art/cherrygit/sngvy-intel/internal/trafficguardast"
)

type TrafficGuardASTDelta struct {
	Upstream      string
	Fork          string
	ComparedPaths int
	ParsedFiles   int
	PartialFiles  int
	Facts         int
	Deltas        int
	Persisted     int64
}

type astFact struct {
	kind, identity string
	details        string
}

// AnalyzeTrafficGuardASTComparison parses immutable Git blobs already pinned by
// repository_comparisons. It never follows mutable branch heads or fetches files.
func AnalyzeTrafficGuardASTComparison(ctx context.Context, db *sql.DB) ([]TrafficGuardASTDelta, error) {
	if db == nil {
		return nil, fmt.Errorf("TrafficGuard AST analysis requires database")
	}
	rows, err := db.QueryContext(ctx, `
SELECT DISTINCT uc.owner||'/'||uc.name, fc.owner||'/'||fc.name,
 c.upstream_repository_id,c.upstream_commit_sha,c.fork_repository_id,c.fork_commit_sha
FROM repository_comparisons c
JOIN repositories uc ON uc.id=c.upstream_repository_id
JOIN repositories fc ON fc.id=c.fork_repository_id
WHERE lower(uc.name)='traffic-guard' AND lower(fc.name)='traffic-guard'
ORDER BY c.upstream_commit_sha,c.fork_commit_sha`)
	if err != nil {
		return nil, err
	}
	type pair struct {
		upstream, fork   string
		uid, fid         int64
		ucommit, fcommit string
	}
	var pairs []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.upstream, &p.fork, &p.uid, &p.ucommit, &p.fid, &p.fcommit); err != nil {
			rows.Close()
			return nil, err
		}
		pairs = append(pairs, p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	results := make([]TrafficGuardASTDelta, 0, len(pairs))
	for _, p := range pairs {
		res := TrafficGuardASTDelta{Upstream: p.upstream, Fork: p.fork}
		files, err := db.QueryContext(ctx, `
SELECT path,upstream_blob_sha,fork_blob_sha
FROM repository_comparisons
WHERE upstream_repository_id=? AND upstream_commit_sha=?
  AND fork_repository_id=? AND fork_commit_sha=?
  AND lower(path) LIKE '%.go'
ORDER BY path`, p.uid, p.ucommit, p.fid, p.fcommit)
		if err != nil {
			return results, err
		}
		type filePair struct{ path, upstreamSHA, forkSHA string }
		var snapshots []filePair
		for files.Next() {
			var f filePair
			if err := files.Scan(&f.path, &f.upstreamSHA, &f.forkSHA); err != nil {
				files.Close()
				return results, err
			}
			snapshots = append(snapshots, f)
		}
		if err := files.Err(); err != nil {
			files.Close()
			return results, err
		}
		files.Close()
		res.ComparedPaths = len(snapshots)

		for _, f := range snapshots {
			upBytes, upPresent, err := readASTBlob(ctx, db, f.upstreamSHA)
			if err != nil {
				return results, fmt.Errorf("read upstream blob %s (%s): %w", f.path, f.upstreamSHA, err)
			}
			forkBytes, forkPresent, err := readASTBlob(ctx, db, f.forkSHA)
			if err != nil {
				return results, fmt.Errorf("read fork blob %s (%s): %w", f.path, f.forkSHA, err)
			}
			upResult := emptyASTResult(f.path)
			forkResult := emptyASTResult(f.path)
			if upPresent {
				upResult = trafficguardast.Analyze(f.path, upBytes)
				res.ParsedFiles++
				if len(upResult.Diagnostics) > 0 {
					res.PartialFiles++
				}
			}
			if forkPresent {
				forkResult = trafficguardast.Analyze(f.path, forkBytes)
				res.ParsedFiles++
				if len(forkResult.Diagnostics) > 0 {
					res.PartialFiles++
				}
			}
			upFacts, err := collectASTFacts(upResult)
			if err != nil {
				return results, err
			}
			forkFacts, err := collectASTFacts(forkResult)
			if err != nil {
				return results, err
			}
			res.Facts += len(upFacts) + len(forkFacts)
			// A parser-reported partial file may contain an incomplete AST. Keep its
			// diagnostics and extracted facts, but never turn missing partial facts
			// into confirmed upstream/fork deltas.
			compareComplete := (!upPresent || len(upResult.Diagnostics) == 0) && (!forkPresent || len(forkResult.Diagnostics) == 0)
			persisted, deltas, err := persistASTPair(ctx, db, p, f, upResult, forkResult, upPresent, forkPresent, upFacts, forkFacts, compareComplete)
			if err != nil {
				return results, fmt.Errorf("persist AST facts for %s: %w", f.path, err)
			}
			res.Persisted += persisted
			res.Deltas += deltas
		}
		results = append(results, res)
	}
	return results, nil
}

func emptyASTResult(path string) trafficguardast.Result {
	return trafficguardast.Result{Path: path, Analyzer: trafficguardast.AnalyzerVersion}
}

func readASTBlob(ctx context.Context, db *sql.DB, sha string) ([]byte, bool, error) {
	if sha == "" {
		return nil, false, nil
	}
	var content, encoding, expectedSHA256 string
	var expectedSize int64
	if err := db.QueryRowContext(ctx, `SELECT content,content_encoding,content_sha256,size FROM content_blobs WHERE git_blob_sha=?`, sha).Scan(&content, &encoding, &expectedSHA256, &expectedSize); err != nil {
		if err == sql.ErrNoRows {
			return nil, false, fmt.Errorf("referenced immutable blob is missing from content_blobs")
		}
		return nil, false, err
	}
	var body []byte
	switch encoding {
	case "", "utf-8":
		body = []byte(content)
	case "base64":
		b, err := base64.StdEncoding.DecodeString(strings.NewReplacer("\n", "", "\r", "").Replace(content))
		if err != nil {
			return nil, false, fmt.Errorf("decode base64 content: %w", err)
		}
		body = b
	default:
		return nil, false, fmt.Errorf("unsupported blob encoding %q", encoding)
	}
	gitHash := sha1.New()
	_, _ = fmt.Fprintf(gitHash, "blob %d\x00", len(body))
	_, _ = gitHash.Write(body)
	if !strings.EqualFold(hex.EncodeToString(gitHash.Sum(nil)), sha) {
		return nil, false, fmt.Errorf("immutable Git blob SHA-1 mismatch for %s", sha)
	}
	if int64(len(body)) != expectedSize {
		return nil, false, fmt.Errorf("stored size mismatch for Git blob %s: expected %d, got %d", sha, expectedSize, len(body))
	}
	digest := sha256.Sum256(body)
	if expectedSHA256 == "" || !strings.EqualFold(hex.EncodeToString(digest[:]), expectedSHA256) {
		return nil, false, fmt.Errorf("stored SHA-256 integrity check failed for Git blob %s", sha)
	}
	return body, true, nil
}

func collectASTFacts(result trafficguardast.Result) ([]astFact, error) {
	facts := make([]astFact, 0, len(result.Symbols)+len(result.Calls)+len(result.CallGraph))
	add := func(kind, identity string, value any) error {
		encoded, err := json.Marshal(value)
		if err != nil {
			return err
		}
		facts = append(facts, astFact{kind: kind, identity: identity, details: string(encoded)})
		return nil
	}
	for _, symbol := range result.Symbols {
		if err := add("symbol", symbol.Name, symbol); err != nil {
			return nil, err
		}
	}
	for _, call := range result.Calls {
		identity := strings.Join([]string{call.Caller, call.Callee, call.Kind, strings.Join(strings.Fields(call.Expression), " ")}, "\x1f")
		if err := add("call", identity, call); err != nil {
			return nil, err
		}
	}
	for _, edge := range result.CallGraph {
		identity := strings.Join([]string{edge.Caller, edge.Callee, fmt.Sprint(edge.Line)}, "\x1f")
		if err := add("call_edge", identity, edge); err != nil {
			return nil, err
		}
	}
	sort.Slice(facts, func(i, j int) bool {
		if facts[i].kind != facts[j].kind {
			return facts[i].kind < facts[j].kind
		}
		return facts[i].identity < facts[j].identity
	})
	return facts, nil
}

func persistASTPair(ctx context.Context, db *sql.DB, p struct {
	upstream, fork   string
	uid, fid         int64
	ucommit, fcommit string
}, f struct{ path, upstreamSHA, forkSHA string }, up, fork trafficguardast.Result, upPresent, forkPresent bool, upFacts, forkFacts []astFact, compareComplete bool) (int64, int, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	upID, err := persistASTFile(ctx, tx, p.uid, p.ucommit, p.fid, p.fcommit, f.path, "upstream", f.upstreamSHA, up, upPresent, now)
	if err != nil {
		return 0, 0, err
	}
	forkID, err := persistASTFile(ctx, tx, p.uid, p.ucommit, p.fid, p.fcommit, f.path, "fork", f.forkSHA, fork, forkPresent, now)
	if err != nil {
		return 0, 0, err
	}
	var persisted int64
	if upPresent {
		n, err := insertASTFacts(ctx, tx, upID, upFacts)
		if err != nil {
			return 0, 0, err
		}
		persisted += n
	}
	if forkPresent {
		n, err := insertASTFacts(ctx, tx, forkID, forkFacts)
		if err != nil {
			return 0, 0, err
		}
		persisted += n
	}
	left, right := make(map[string]astFact), make(map[string]astFact)
	for _, fact := range upFacts {
		left[fact.kind+"\x00"+fact.identity] = fact
	}
	for _, fact := range forkFacts {
		right[fact.kind+"\x00"+fact.identity] = fact
	}
	keys := make(map[string]bool, len(left)+len(right))
	for key := range left {
		keys[key] = true
	}
	for key := range right {
		keys[key] = true
	}
	ordered := make([]string, 0, len(keys))
	for key := range keys {
		ordered = append(ordered, key)
	}
	sort.Strings(ordered)
	var deltaCount int
	if compareComplete {
		for _, key := range ordered {
			u, uok := left[key]
			v, vok := right[key]
			delta := "shared"
			if !uok {
				delta = "added_in_fork"
			} else if !vok {
				delta = "missing_in_fork"
			}
			kind, identity, _ := strings.Cut(key, "\x00")
			var uDetails, fDetails string
			if uok {
				uDetails = u.details
			}
			if vok {
				fDetails = v.details
			}
			res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO traffic_guard_ast_deltas(upstream_repository_id,upstream_commit_sha,fork_repository_id,fork_commit_sha,path,fact_kind,identity,delta,upstream_present,fork_present,upstream_parse_complete,fork_parse_complete,upstream_details_json,fork_details_json,analyzer_version,observed_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, p.uid, p.ucommit, p.fid, p.fcommit, f.path, kind, identity, delta, boolInt(uok), boolInt(vok), boolInt(upPresent && len(up.Diagnostics) == 0), boolInt(forkPresent && len(fork.Diagnostics) == 0), uDetails, fDetails, trafficguardast.AnalyzerVersion, now)
			if err != nil {
				return 0, 0, err
			}
			n, _ := res.RowsAffected()
			persisted += n
			deltaCount++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return persisted, deltaCount, nil
}

func persistASTFile(ctx context.Context, tx *sql.Tx, uid int64, ucommit string, fid int64, fcommit, path, side, blobSHA string, result trafficguardast.Result, present bool, now string) (int64, error) {
	if !present {
		return 0, nil
	}
	imports, err := json.Marshal(result.Imports)
	if err != nil {
		return 0, err
	}
	diagnostics, err := json.Marshal(result.Diagnostics)
	if err != nil {
		return 0, err
	}
	parseComplete := len(result.Diagnostics) == 0
	res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO traffic_guard_ast_files(upstream_repository_id,upstream_commit_sha,fork_repository_id,fork_commit_sha,path,side,git_blob_sha,content_sha256,package_name,imports_json,diagnostics_json,parse_complete,analyzer_version,observed_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, uid, ucommit, fid, fcommit, path, side, blobSHA, result.ContentSHA, result.Package, string(imports), string(diagnostics), boolInt(parseComplete), trafficguardast.AnalyzerVersion, now)
	if err != nil {
		return 0, err
	}
	_ = res
	var id int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM traffic_guard_ast_files WHERE upstream_repository_id=? AND upstream_commit_sha=? AND fork_repository_id=? AND fork_commit_sha=? AND path=? AND side=? AND analyzer_version=?`, uid, ucommit, fid, fcommit, path, side, trafficguardast.AnalyzerVersion).Scan(&id)
	return id, err
}

func insertASTFacts(ctx context.Context, tx *sql.Tx, fileID int64, facts []astFact) (int64, error) {
	var inserted int64
	for _, fact := range facts {
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO traffic_guard_ast_facts(file_id,fact_kind,identity,details_json) VALUES(?,?,?,?)`, fileID, fact.kind, fact.identity, fact.details)
		if err != nil {
			return inserted, err
		}
		n, _ := res.RowsAffected()
		inserted += n
	}
	return inserted, nil
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
