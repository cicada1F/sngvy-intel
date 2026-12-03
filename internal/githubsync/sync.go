package githubsync

import (
	"context"
	"database/sql"
	"encoding/base64"
	"fmt"
	"path"
	"strings"
	"time"

	gh "git.cherryon.art/cherrygit/sngvy-intel/internal/github"
)

type Repository struct {
	Owner, Name, Branch, Profile, Upstream string
	Include, Exclude                       []string
}
type Source interface {
	Repo(context.Context, string, string) (gh.Repository, error)
	Commits(context.Context, string, string, string, int) ([]gh.Commit, error)
	Tree(context.Context, string, string, string) (gh.Tree, error)
	File(context.Context, string, string, string, string) (gh.Content, error)
}
type Syncer struct {
	DB      *sql.DB
	Source  Source
	PerPage int
}
type Result struct {
	Repository                              string
	Commit                                  string
	Downloaded, Unchanged, Deleted, Skipped int
}

func matches(patterns []string, name string) bool {
	for _, p := range patterns {
		if strings.HasSuffix(p, "/**") && strings.HasPrefix(name, strings.TrimSuffix(p, "**")) {
			return true
		}
		if ok, _ := path.Match(p, name); ok {
			return true
		}
		if strings.HasPrefix(p, "**/") {
			suffix := strings.TrimPrefix(p, "**/")
			parts := strings.Split(name, "/")
			for i := range parts {
				if ok, _ := path.Match(suffix, strings.Join(parts[i:], "/")); ok {
					return true
				}
			}
		}
	}
	return false
}
func selected(r Repository, name string) bool {
	include := len(r.Include) == 0 || matches(r.Include, name)
	return include && !matches(r.Exclude, name)
}

// Run records an immutable snapshot for the newest commit. Existing blobs are fetched only
// when their Git tree SHA changes; deletions are represented as tombstone observations.
func (s *Syncer) Run(ctx context.Context, r Repository) (Result, error) {
	var out Result
	out.Repository = r.Owner + "/" + r.Name
	if s.DB == nil || s.Source == nil {
		return out, fmt.Errorf("syncer requires database and GitHub source")
	}
	meta, err := s.Source.Repo(ctx, r.Owner, r.Name)
	if err != nil {
		return out, err
	}
	branch := r.Branch
	if branch == "" || branch == "auto" {
		branch = meta.DefaultBranch
	}
	if branch == "" {
		return out, fmt.Errorf("default branch is empty")
	}
	n := s.PerPage
	if n < 1 || n > 100 {
		n = 100
	}
	commits, err := s.Source.Commits(ctx, r.Owner, r.Name, branch, n)
	if err != nil {
		return out, err
	}
	if len(commits) == 0 {
		return out, fmt.Errorf("repository has no commits")
	}
	head := commits[0]
	tree, err := s.Source.Tree(ctx, r.Owner, r.Name, head.SHA)
	if err != nil {
		return out, err
	}
	if tree.Truncated {
		return out, fmt.Errorf("GitHub recursive tree is truncated; refusing incomplete snapshot")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var repoID int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM repositories WHERE owner=? AND name=?`, r.Owner, r.Name).Scan(&repoID)
	if err == sql.ErrNoRows {
		res, e := tx.ExecContext(ctx, `INSERT INTO repositories(owner,name,branch,profile,upstream,last_commit) VALUES(?,?,?,?,?,?)`, r.Owner, r.Name, branch, r.Profile, r.Upstream, "")
		if e != nil {
			return out, e
		}
		repoID, e = res.LastInsertId()
		if e != nil {
			return out, e
		}
	} else if err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE repositories SET branch=?,profile=?,upstream=? WHERE id=?`, branch, r.Profile, r.Upstream, repoID); err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO commits(repository_id,sha,message,author,committed_at,observed_at) VALUES(?,?,?,?,?,?)`, repoID, head.SHA, head.CommitData.Message, head.CommitData.Author.Name, head.CommitData.Author.Date.UTC().Format(time.RFC3339Nano), now); err != nil {
		return out, err
	}
	present := map[string]bool{}
	for _, entry := range tree.Tree {
		if entry.Type != "blob" {
			continue
		}
		if !selected(r, entry.Path) {
			out.Skipped++
			continue
		}
		present[entry.Path] = true
		// GitHub's Contents API has a practical size ceiling; avoid downloading
		// oversized blobs and record them as skipped rather than failing the repo.
		if entry.Size > 512*1024 {
			out.Skipped++
			continue
		}
		var oldSHA string
		e := tx.QueryRowContext(ctx, `SELECT sha FROM files WHERE repository_id=? AND path=? ORDER BY id DESC LIMIT 1`, repoID, entry.Path).Scan(&oldSHA)
		if e == nil && oldSHA == entry.SHA {
			var oldState string
			if se := tx.QueryRowContext(ctx, `SELECT state FROM files WHERE repository_id=? AND path=? ORDER BY id DESC LIMIT 1`, repoID, entry.Path).Scan(&oldState); se != nil {
				return out, se
			}
			if oldState == "present" {
				out.Unchanged++
				continue
			}
		}
		if e != nil && e != sql.ErrNoRows {
			return out, e
		}
		content, e := s.Source.File(ctx, r.Owner, r.Name, entry.Path, head.SHA)
		if e != nil {
			return out, fmt.Errorf("download %s: %w", entry.Path, e)
		}
		raw := strings.ReplaceAll(content.Content, "\n", "")
		var body []byte
		switch content.Encoding {
		case "base64":
			body, e = base64.StdEncoding.DecodeString(raw)
			if e != nil {
				return out, fmt.Errorf("decode %s: %w", entry.Path, e)
			}
		case "":
			body = []byte(content.Content)
		default:
			return out, fmt.Errorf("unsupported GitHub content encoding %q for %s", content.Encoding, entry.Path)
		}
		if _, e = tx.ExecContext(ctx, `INSERT OR IGNORE INTO files(repository_id,path,sha,size,content,commit_sha,state,observed_at) VALUES(?,?,?,?,?,?, 'present',?)`, repoID, entry.Path, entry.SHA, len(body), string(body), head.SHA, now); e != nil {
			return out, e
		}
		out.Downloaded++
	}
	rows, e := tx.QueryContext(ctx, `SELECT path FROM files WHERE repository_id=? AND state='present' GROUP BY path`, repoID)
	if e != nil {
		return out, e
	}
	var removed []string
	for rows.Next() {
		var p string
		if e = rows.Scan(&p); e != nil {
			rows.Close()
			return out, e
		}
		if !present[p] && selected(r, p) {
			removed = append(removed, p)
		}
	}
	if e = rows.Err(); e != nil {
		rows.Close()
		return out, e
	}
	rows.Close()
	for _, p := range removed {
		if _, e = tx.ExecContext(ctx, `INSERT OR IGNORE INTO files(repository_id,path,sha,size,content,commit_sha,state,observed_at) VALUES(?,?, '',0,'',?,'deleted',?)`, repoID, p, head.SHA, now); e != nil {
			return out, e
		}
		out.Deleted++
	}
	if _, err = tx.ExecContext(ctx, `UPDATE repositories SET last_commit=?,last_synced_at=? WHERE id=?`, head.SHA, now, repoID); err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_log(actor,action,target,details,result,created_at) VALUES('github-sync','repository.snapshot',?,?,?,?)`, out.Repository, fmt.Sprintf(`{"commit":"%s","downloaded":%d,"deleted":%d}`, head.SHA, out.Downloaded, out.Deleted), "success", now); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	out.Commit = head.SHA
	return out, nil
}
