package githubsync

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"

	gh "git.cherryon.art/cherrygit/sngvy-intel/internal/github"
)

// historicalSnapshot is an immutable view of selected paths at one commit.
type historicalSnapshot struct {
	commit  gh.Commit
	entries map[string]gh.TreeEntry
	blobs   map[string]storedBlob
	deleted []string
}

type storedBlob struct {
	content  string
	encoding string
	digest   string
	size     int64
}

// buildHistoricalSnapshots materializes each newly discovered commit oldest-first.
// Blob bytes are fetched once per unique Git blob SHA, while path observations are
// recorded for every commit so unchanged files retain commit-level provenance.
func (s *Syncer) buildHistoricalSnapshots(ctx context.Context, r Repository, commits []gh.Commit, known map[string]bool, seedFromLastHead bool) ([]historicalSnapshot, error) {
	out := make([]historicalSnapshot, 0, len(commits))
	previous := map[string]bool{}
	// Seed the diff baseline from the last fully synchronized head. This makes
	// deletions in an incremental catch-up attributable to the first new commit.
	var lastHead string
	if seedFromLastHead {
		if err := s.DB.QueryRowContext(ctx, `SELECT last_commit FROM repositories WHERE owner=? AND name=?`, r.Owner, r.Name).Scan(&lastHead); err != nil {
			return nil, fmt.Errorf("load historical baseline head: %w", err)
		}
	}
	if lastHead != "" {
		rows, err := s.DB.QueryContext(ctx, `SELECT path FROM file_observations WHERE repository_id=(SELECT id FROM repositories WHERE owner=? AND name=?) AND commit_sha=? AND state='present'`, r.Owner, r.Name, lastHead)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				rows.Close()
				return nil, err
			}
			previous[p] = true
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	blobCache := map[string]storedBlob{}
	// The API returns newest-first; history must be applied oldest-first.
	for i := len(commits) - 1; i >= 0; i-- {
		commit := commits[i]
		if known[commit.SHA] {
			// During a branch rewrite the stored head may no longer be reachable.
			// Rebuild the diff baseline from the newest already-ingested ancestor
			// encountered while walking oldest-first, rather than starting empty.
			if !seedFromLastHead {
				paths, err := loadPresentPaths(ctx, s.DB, r.Owner, r.Name, commit.SHA)
				if err != nil {
					return nil, fmt.Errorf("load known historical baseline %s: %w", commit.SHA, err)
				}
				previous = paths
			}
			continue
		}
		tree, err := s.Source.Tree(ctx, r.Owner, r.Name, commit.SHA)
		if err != nil {
			return nil, fmt.Errorf("load tree for commit %s: %w", commit.SHA, err)
		}
		if tree.Truncated {
			return nil, fmt.Errorf("tree for historical commit %s is truncated; refusing incomplete history", commit.SHA)
		}
		snap := historicalSnapshot{commit: commit, entries: map[string]gh.TreeEntry{}, blobs: map[string]storedBlob{}}
		current := map[string]bool{}
		for _, entry := range tree.Tree {
			if entry.Type != "blob" || !selected(r, entry.Path) {
				continue
			}
			current[entry.Path] = true
			snap.entries[entry.Path] = entry
			if _, ok := blobCache[entry.SHA]; ok {
				snap.blobs[entry.SHA] = blobCache[entry.SHA]
				continue
			}
			var exists int
			err = s.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM content_blobs WHERE git_blob_sha=?`, entry.SHA).Scan(&exists)
			if err != nil {
				return nil, err
			}
			if exists > 0 {
				var b storedBlob
				err = s.DB.QueryRowContext(ctx, `SELECT content,content_encoding,content_sha256,size FROM content_blobs WHERE git_blob_sha=?`, entry.SHA).Scan(&b.content, &b.encoding, &b.digest, &b.size)
				if err != nil {
					return nil, err
				}
				body, decodeErr := decodeGitContent(b.content, b.encoding)
				if decodeErr != nil {
					return nil, fmt.Errorf("decode cached historical blob %s: %w", entry.Path, decodeErr)
				}
				if err := verifyGitBlob(entry.SHA, body); err != nil {
					return nil, fmt.Errorf("verify cached historical blob %s: %w", entry.Path, err)
				}
				digest := sha256.Sum256(body)
				if int64(len(body)) != b.size || !strings.EqualFold(hex.EncodeToString(digest[:]), b.digest) {
					return nil, fmt.Errorf("cached historical blob %s failed size/SHA-256 integrity check", entry.Path)
				}
				blobCache[entry.SHA] = b
				snap.blobs[entry.SHA] = b
				continue
			}
			blob, fetchErr := s.Source.Blob(ctx, r.Owner, r.Name, entry.SHA)
			if fetchErr != nil {
				return nil, fmt.Errorf("download historical blob %s (%s): %w", entry.Path, entry.SHA, fetchErr)
			}
			body, decodeErr := decodeGitContent(blob.Content, blob.Encoding)
			if decodeErr != nil {
				return nil, fmt.Errorf("decode historical blob %s: %w", entry.Path, decodeErr)
			}
			if err := verifyGitBlob(entry.SHA, body); err != nil {
				return nil, fmt.Errorf("verify historical blob %s: %w", entry.Path, err)
			}
			if entry.Size >= 0 && int64(len(body)) != entry.Size {
				return nil, fmt.Errorf("verify historical blob %s: blob size %d does not match Git tree size %d", entry.Path, len(body), entry.Size)
			}
			if blob.SHA != "" && !strings.EqualFold(blob.SHA, entry.SHA) {
				return nil, fmt.Errorf("verify historical blob %s: GitHub returned SHA %s, expected %s", entry.Path, blob.SHA, entry.SHA)
			}
			content, encoding, digest := encodeStoredContent(body)
			b := storedBlob{content: content, encoding: encoding, digest: digest, size: int64(len(body))}
			blobCache[entry.SHA] = b
			snap.blobs[entry.SHA] = b
		}
		snap.deleted = deletedPaths(previous, current)
		out = append(out, snap)
		previous = current
	}
	return out, nil
}

func persistHistoricalSnapshots(ctx context.Context, tx *sql.Tx, repoID int64, snapshots []historicalSnapshot, now string) error {
	for _, snap := range snapshots {
		for sha, blob := range snap.blobs {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO content_blobs(git_blob_sha,content,content_encoding,content_sha256,size,created_at) VALUES(?,?,?,?,?,?)`, sha, blob.content, blob.encoding, blob.digest, blob.size, now); err != nil {
				return err
			}
		}
		for p, entry := range snap.entries {
			blob := snap.blobs[entry.SHA]
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO file_observations(repository_id,path,commit_sha,git_blob_sha,size,state,observed_at) VALUES(?,?,?,?,?,'present',?)`, repoID, p, snap.commit.SHA, entry.SHA, blob.size, now); err != nil {
				return err
			}
		}
		for _, p := range snap.deleted {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO file_observations(repository_id,path,commit_sha,git_blob_sha,size,state,observed_at) VALUES(?,?,?,'',0,'deleted',?)`, repoID, p, snap.commit.SHA, now); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO commit_ingestions(repository_id,commit_sha,completed_at,file_count,deletion_count) VALUES(?,?,?,?,?)`, repoID, snap.commit.SHA, now, len(snap.entries), len(snap.deleted)); err != nil {
			return err
		}
	}
	return nil
}

func commitKnownSet(ctx context.Context, db *sql.DB, repoID int64, commits []gh.Commit) (map[string]bool, error) {
	known := make(map[string]bool, len(commits))
	for _, c := range commits {
		var one int
		err := db.QueryRowContext(ctx, `SELECT 1 FROM commit_ingestions WHERE repository_id=? AND commit_sha=?`, repoID, c.SHA).Scan(&one)
		if err == nil {
			known[c.SHA] = true
		} else if err != sql.ErrNoRows {
			return nil, err
		}
	}
	return known, nil
}

func deletedPaths(previous, current map[string]bool) []string {
	deleted := make([]string, 0)
	for p := range previous {
		if !current[p] {
			deleted = append(deleted, p)
		}
	}
	return deleted
}

func loadPresentPaths(ctx context.Context, db *sql.DB, owner, repo, commit string) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT path FROM file_observations WHERE repository_id=(SELECT id FROM repositories WHERE owner=? AND name=?) AND commit_sha=? AND state='present'`, owner, repo, commit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	paths := make(map[string]bool)
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		paths[path] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return paths, nil
}
