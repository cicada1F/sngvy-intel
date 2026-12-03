package githubsync

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"
)

// FileDifference describes one path in a pinned upstream/fork snapshot pair.
// It is source-control metadata only; it is never an IOC or maliciousness verdict.
type FileDifference struct {
	Path        string
	Status      string
	UpstreamSHA string
	ForkSHA     string
}

type ForkComparison struct {
	Upstream       string
	Fork           string
	UpstreamCommit string
	ForkCommit     string
	Identical      int
	Modified       int
	ForkOnly       int
	UpstreamOnly   int
	ComparedPaths  int
	Persisted      int64
}

// CompareFileStates performs a deterministic path-level comparison of two
// selected-file snapshots. SHA values are Git blob object IDs, not IOC values.
func CompareFileStates(upstream, fork map[string]string) []FileDifference {
	all := make(map[string]struct{}, len(upstream)+len(fork))
	for p := range upstream {
		all[p] = struct{}{}
	}
	for p := range fork {
		all[p] = struct{}{}
	}
	paths := make([]string, 0, len(all))
	for p := range all {
		paths = append(paths, p)
	}
	// Keep output stable across runs and database insertion order.
	sort.Strings(paths)
	out := make([]FileDifference, 0, len(paths))
	for _, p := range paths {
		u, hasUpstream := upstream[p]
		f, hasFork := fork[p]
		d := FileDifference{Path: p, UpstreamSHA: u, ForkSHA: f}
		switch {
		case hasUpstream && hasFork && u == f:
			d.Status = "identical"
		case hasUpstream && hasFork:
			d.Status = "modified"
		case hasFork:
			d.Status = "fork_only"
		default:
			d.Status = "upstream_only"
		}
		out = append(out, d)
	}
	return out
}

// CompareRelatedRepositories compares configured upstream/fork relationships
// touching the repository that was just synchronized. It is safe to call after
// every sync: pinned commit pairs have a uniqueness constraint and are immutable.
func (s *Syncer) CompareRelatedRepositories(ctx context.Context, owner, name string) ([]ForkComparison, error) {
	if s.DB == nil {
		return nil, fmt.Errorf("fork comparison requires a database")
	}
	canonical := owner + "/" + name
	rows, err := s.DB.QueryContext(ctx, `SELECT owner,name,upstream FROM repositories WHERE (owner=? AND name=? AND upstream<>'') OR lower(upstream)=lower(?)`, owner, name, canonical)
	if err != nil {
		return nil, err
	}
	type relation struct{ forkOwner, forkName, upstream string }
	var relations []relation
	for rows.Next() {
		var rel relation
		if err := rows.Scan(&rel.forkOwner, &rel.forkName, &rel.upstream); err != nil {
			rows.Close()
			return nil, err
		}
		relations = append(relations, rel)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	results := make([]ForkComparison, 0, len(relations))
	for _, rel := range relations {
		upstreamOwner, upstreamName, ok := strings.Cut(rel.upstream, "/")
		if !ok || upstreamOwner == "" || upstreamName == "" || strings.Contains(upstreamName, "/") {
			return nil, fmt.Errorf("invalid upstream relation %q for %s/%s; expected owner/repository", rel.upstream, rel.forkOwner, rel.forkName)
		}
		comparison, ready, err := s.compareRelation(ctx, upstreamOwner, upstreamName, rel.forkOwner, rel.forkName)
		if err != nil {
			return nil, err
		}
		if ready {
			results = append(results, comparison)
		}
	}
	return results, nil
}

func (s *Syncer) compareRelation(ctx context.Context, upstreamOwner, upstreamName, forkOwner, forkName string) (ForkComparison, bool, error) {
	result := ForkComparison{Upstream: upstreamOwner + "/" + upstreamName, Fork: forkOwner + "/" + forkName}
	var upstreamID, forkID int64
	err := s.DB.QueryRowContext(ctx, `SELECT id,last_commit FROM repositories WHERE owner=? AND name=?`, upstreamOwner, upstreamName).Scan(&upstreamID, &result.UpstreamCommit)
	if err == sql.ErrNoRows {
		return result, false, nil
	}
	if err != nil {
		return result, false, err
	}
	err = s.DB.QueryRowContext(ctx, `SELECT id,last_commit FROM repositories WHERE owner=? AND name=?`, forkOwner, forkName).Scan(&forkID, &result.ForkCommit)
	if err == sql.ErrNoRows {
		return result, false, nil
	}
	if err != nil {
		return result, false, err
	}
	if result.UpstreamCommit == "" || result.ForkCommit == "" {
		return result, false, nil
	}
	upstreamFiles, err := loadCommitFileStates(ctx, s.DB, upstreamID, result.UpstreamCommit)
	if err != nil {
		return result, false, err
	}
	forkFiles, err := loadCommitFileStates(ctx, s.DB, forkID, result.ForkCommit)
	if err != nil {
		return result, false, err
	}
	differences := CompareFileStates(upstreamFiles, forkFiles)
	result.ComparedPaths = len(differences)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return result, false, err
	}
	defer tx.Rollback()
	for _, diff := range differences {
		inserted, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO repository_comparisons(upstream_repository_id,upstream_commit_sha,fork_repository_id,fork_commit_sha,path,status,upstream_blob_sha,fork_blob_sha,compared_at) VALUES(?,?,?,?,?,?,?,?,?)`, upstreamID, result.UpstreamCommit, forkID, result.ForkCommit, diff.Path, diff.Status, diff.UpstreamSHA, diff.ForkSHA, now)
		if err != nil {
			return result, false, err
		}
		if affected, affectedErr := inserted.RowsAffected(); affectedErr == nil {
			result.Persisted += affected
		}
		switch diff.Status {
		case "identical":
			result.Identical++
		case "modified":
			result.Modified++
		case "fork_only":
			result.ForkOnly++
		case "upstream_only":
			result.UpstreamOnly++
		}
	}
	if err := tx.Commit(); err != nil {
		return result, false, err
	}
	return result, true, nil
}

func loadCommitFileStates(ctx context.Context, db *sql.DB, repoID int64, commit string) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT path,git_blob_sha FROM file_observations WHERE repository_id=? AND commit_sha=? AND state='present'`, repoID, commit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := make(map[string]string)
	for rows.Next() {
		var path, sha string
		if err := rows.Scan(&path, &sha); err != nil {
			return nil, err
		}
		files[path] = sha
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return files, nil
}
