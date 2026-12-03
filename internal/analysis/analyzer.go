// Package analysis extracts typed indicators from immutable GitHub file
// observations and persists their source-specific context and provenance.
package analysis

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"git.cherryon.art/cherrygit/sngvy-intel/internal/intel"
)

const AnalyzerVersion = "0.1.0"

// effectiveAnalyzerVersion includes the source-policy digest so a manifest
// semantics change causes a new analysis run instead of silently reusing stale
// classifications from an earlier policy.
func effectiveAnalyzerVersion(semantics string) string {
	digest := sha256.Sum256([]byte(semantics))
	return fmt.Sprintf("%s-%x", AnalyzerVersion, digest[:6])
}

type Policy struct {
	Classification string
	Direction      string
	Confidence     float64
}

type Result struct {
	Repository    string
	Commit        string
	Files         int
	SkippedBinary int
	Indicators    int
	Observations  int
}

// PolicyForSemantics describes what a source represents. It deliberately never
// produces a malicious verdict or an enforcement action.
func PolicyForSemantics(semantics string) Policy {
	switch strings.TrimSpace(semantics) {
	case "geographic-reference-not-malicious":
		return Policy{Classification: "geographic_reference", Direction: "unknown", Confidence: 0.5}
	case "candidate-only-requires-corroboration":
		return Policy{Classification: "candidate", Direction: "unknown", Confidence: 0.25}
	case "outbound-destination-intelligence":
		return Policy{Classification: "outbound_destination", Direction: "outbound", Confidence: 0.65}
	case "distinguish-peer-dht-bootstrap-and-flow; no-auto-malicious-classification":
		return Policy{Classification: "network_behavior_reference", Direction: "unknown", Confidence: 0.4}
	default:
		return Policy{Classification: "unclassified_reference", Direction: "unknown", Confidence: 0.35}
	}
}

// AnalyzePending processes every ingested commit that has no successful run for
// this profile/version. Each commit is committed atomically, making retries safe.
func AnalyzePending(ctx context.Context, db *sql.DB, owner, repo, profile, semantics string) ([]Result, error) {
	if db == nil || owner == "" || repo == "" || profile == "" {
		return nil, fmt.Errorf("analysis requires database, repository and profile")
	}
	var repoID int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM repositories WHERE owner=? AND name=?`, owner, repo).Scan(&repoID); err != nil {
		return nil, err
	}
	analyzerVersion := effectiveAnalyzerVersion(semantics)
	rows, err := db.QueryContext(ctx, `
SELECT c.sha, COALESCE(NULLIF(c.committed_at,''),c.observed_at)
FROM commits c
JOIN commit_ingestions ci ON ci.repository_id=c.repository_id AND ci.commit_sha=c.sha
LEFT JOIN analysis_run_keys ark ON ark.repository_id=c.repository_id AND ark.commit_sha=c.sha AND ark.profile=? AND ark.analyzer_version=?
LEFT JOIN analysis_runs ar ON ar.id=ark.run_id AND ar.state='succeeded'
WHERE c.repository_id=? AND ar.id IS NULL
ORDER BY COALESCE(NULLIF(c.committed_at,''),c.observed_at), c.id`, profile, analyzerVersion, repoID)
	if err != nil {
		return nil, err
	}
	type pending struct{ sha, seen string }
	var commits []pending
	for rows.Next() {
		var c pending
		if err := rows.Scan(&c.sha, &c.seen); err != nil {
			rows.Close()
			return nil, err
		}
		commits = append(commits, c)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	results := make([]Result, 0, len(commits))
	for _, c := range commits {
		res, err := analyzeCommit(ctx, db, repoID, owner+"/"+repo, c.sha, c.seen, profile, semantics, analyzerVersion)
		if err != nil {
			return results, fmt.Errorf("analyze %s/%s commit %s: %w", owner, repo, c.sha, err)
		}
		results = append(results, res)
	}
	return results, nil
}

func analyzeCommit(ctx context.Context, db *sql.DB, repoID int64, repository, commit, seen, profile, semantics, analyzerVersion string) (Result, error) {
	result := Result{Repository: repository, Commit: commit}
	policy := PolicyForSemantics(semantics)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	var idBytes [16]byte
	if _, err := rand.Read(idBytes[:]); err != nil {
		return result, err
	}
	runID := hex.EncodeToString(idBytes[:])
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	var actualRunID string
	err = tx.QueryRowContext(ctx, `SELECT run_id FROM analysis_run_keys WHERE repository_id=? AND commit_sha=? AND profile=? AND analyzer_version=?`, repoID, commit, profile, analyzerVersion).Scan(&actualRunID)
	if err == sql.ErrNoRows {
		// The run row must exist before its identity key because SQLite enforces
		// the key's foreign key immediately. The unique key remains the arbiter
		// if another process races to create the same analysis identity.
		if _, err = tx.ExecContext(ctx, `INSERT INTO analysis_runs(id,repository_id,commit_sha,profile,analyzer_version,state,started_at) VALUES(?,?,?,?,?,'running',?)`, runID, repoID, commit, profile, analyzerVersion, now); err != nil {
			return result, err
		}
		if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO analysis_run_keys(repository_id,commit_sha,profile,analyzer_version,run_id) VALUES(?,?,?,?,?)`, repoID, commit, profile, analyzerVersion, runID); err != nil {
			return result, err
		}
		if err = tx.QueryRowContext(ctx, `SELECT run_id FROM analysis_run_keys WHERE repository_id=? AND commit_sha=? AND profile=? AND analyzer_version=?`, repoID, commit, profile, analyzerVersion).Scan(&actualRunID); err != nil {
			return result, err
		}
		if actualRunID != runID {
			if _, err = tx.ExecContext(ctx, `UPDATE analysis_runs SET state='superseded',finished_at=?,error='concurrent analysis identity claim' WHERE id=?`, now, runID); err != nil {
				return result, err
			}
		}
	} else if err != nil {
		return result, err
	}
	var state string
	if err = tx.QueryRowContext(ctx, `SELECT state FROM analysis_runs WHERE id=?`, actualRunID).Scan(&state); err != nil {
		return result, err
	}
	if state == "succeeded" {
		return result, tx.Commit()
	}
	if _, err = tx.ExecContext(ctx, `UPDATE analysis_runs SET state='running',started_at=?,finished_at=NULL,error='' WHERE id=?`, now, actualRunID); err != nil {
		return result, err
	}

	files, err := tx.QueryContext(ctx, `
SELECT fo.path, fo.state, COALESCE(cb.content,''), COALESCE(cb.content_encoding,'utf-8'), COALESCE(cb.content_sha256,'')
FROM file_observations fo
LEFT JOIN content_blobs cb ON cb.git_blob_sha=fo.git_blob_sha
WHERE fo.repository_id=? AND fo.commit_sha=?
ORDER BY fo.path`, repoID, commit)
	if err != nil {
		return result, err
	}
	type sourceFile struct{ path, state, content, encoding, digest string }
	var sourceFiles []sourceFile
	for files.Next() {
		var f sourceFile
		if err := files.Scan(&f.path, &f.state, &f.content, &f.encoding, &f.digest); err != nil {
			files.Close()
			return result, err
		}
		sourceFiles = append(sourceFiles, f)
	}
	if err := files.Err(); err != nil {
		files.Close()
		return result, err
	}
	files.Close()

	indicatorSet := map[string]bool{}
	for _, f := range sourceFiles {
		if repository == "sngvy/RussianSubnetsHandbook" {
			var bodyForRanges []byte
			processable := f.state == "deleted"
			if f.state == "present" {
				switch f.encoding {
				case "utf-8":
					bodyForRanges = []byte(f.content)
					processable = true
				case "base64":
					bodyForRanges, err = base64.StdEncoding.DecodeString(f.content)
					if err != nil {
						return result, fmt.Errorf("decode network range source %s: %w", f.path, err)
					}
					processable = utf8.Valid(bodyForRanges)
				default:
					processable = false
				}
			}
			if processable {
				if err := recordNetworkRangeSnapshot(ctx, tx, repoID, f.path, commit, f.state, string(bodyForRanges), semantics, f.digest, seen); err != nil {
					return result, fmt.Errorf("record network ranges for %s: %w", f.path, err)
				}
			}
		}
		if f.state != "present" {
			continue
		}
		var body []byte
		switch f.encoding {
		case "utf-8":
			body = []byte(f.content)
		case "base64":
			body, err = base64.StdEncoding.DecodeString(f.content)
			if err != nil {
				return result, fmt.Errorf("decode stored blob for %s: %w", f.path, err)
			}
			if !utf8.Valid(body) {
				result.SkippedBinary++
				continue
			}
		default:
			result.SkippedBinary++
			continue
		}
		result.Files++
		// RussianSubnetsHandbook has its own CIDR model. Do not duplicate its
		// addresses and prefixes into generic IOC indicators.
		if repository == "sngvy/RussianSubnetsHandbook" {
			continue
		}
		for _, item := range intel.Extract(string(body)) {
			direction := policy.Direction
			confidence := policy.Confidence
			key := item.Kind + "\x00" + item.Value + "\x00" + direction
			indicatorSet[key] = true
			if _, err = tx.ExecContext(ctx, `INSERT INTO indicators(kind,value,direction,confidence,first_seen,last_seen) VALUES(?,?,?,?,?,?) ON CONFLICT(kind,value,direction) DO UPDATE SET first_seen=MIN(indicators.first_seen,excluded.first_seen),last_seen=MAX(indicators.last_seen,excluded.last_seen)`, item.Kind, item.Value, direction, confidence, seen, seen); err != nil {
				return result, err
			}
			var indicatorID int64
			if err = tx.QueryRowContext(ctx, `SELECT id FROM indicators WHERE kind=? AND value=? AND direction=?`, item.Kind, item.Value, direction).Scan(&indicatorID); err != nil {
				return result, err
			}
			if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO provenance(indicator_id,repository_id,file_path,commit_sha,observed_at) VALUES(?,?,?,?,?)`, indicatorID, repoID, f.path, commit, seen); err != nil {
				return result, err
			}
			inserted, insertErr := tx.ExecContext(ctx, `INSERT OR IGNORE INTO indicator_observations(indicator_id,repository_id,file_path,commit_sha,source_semantics,analyzer_version,classification,direction,confidence,content_sha256,observed_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, indicatorID, repoID, f.path, commit, semantics, analyzerVersion, policy.Classification, direction, confidence, f.digest, seen)
			if insertErr != nil {
				return result, insertErr
			}
			if n, _ := inserted.RowsAffected(); n == 1 {
				result.Observations++
			}
		}
	}
	result.Indicators = len(indicatorSet)
	if _, err = tx.ExecContext(ctx, `UPDATE analysis_runs SET state='succeeded',finished_at=?,error='' WHERE id=?`, time.Now().UTC().Format(time.RFC3339Nano), actualRunID); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_log(actor,action,target,details,result,created_at) VALUES('analysis-worker','commit.analyze',?,?,?,?)`, repository, fmt.Sprintf(`{"commit":"%s","files":%d,"indicators":%d,"observations":%d,"skipped_binary":%d}`, commit, result.Files, result.Indicators, result.Observations, result.SkippedBinary), "success", now); err != nil {
		return result, err
	}
	return result, tx.Commit()
}
