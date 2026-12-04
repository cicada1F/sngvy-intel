package githubsync

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	gh "git.cherryon.art/cherrygit/sngvy-intel/internal/github"
)

type Repository struct {
	Owner, Name, Branch, Profile, Upstream string
	Include, Exclude                       []string
}
type Source interface {
	Repo(context.Context, string, string) (gh.Repository, error)
	CommitsPage(context.Context, string, string, string, int, int) ([]gh.Commit, error)
	Tree(context.Context, string, string, string) (gh.Tree, error)
	File(context.Context, string, string, string, string) (gh.Content, error)
	Blob(context.Context, string, string, string) (gh.Blob, error)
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
	HistoricalCommits                       int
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

func decodeGitContent(encoded, encoding string) ([]byte, error) {
	switch encoding {
	case "base64":
		return base64.StdEncoding.DecodeString(strings.NewReplacer("\n", "", "\r", "").Replace(encoded))
	case "":
		return []byte(encoded), nil
	default:
		return nil, fmt.Errorf("unsupported GitHub content encoding %q", encoding)
	}
}

func gitBlobSHA(body []byte) string {
	h := sha1.New()
	_, _ = fmt.Fprintf(h, "blob %d\x00", len(body))
	_, _ = h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

func verifyGitBlob(expected string, body []byte) error {
	if expected == "" {
		return fmt.Errorf("Git tree entry has an empty blob SHA")
	}
	actual := gitBlobSHA(body)
	if !strings.EqualFold(actual, expected) {
		return fmt.Errorf("Git blob integrity check failed: expected %s, got %s", expected, actual)
	}
	return nil
}

func encodeStoredContent(body []byte) (string, string, string) {
	stored, encoding := string(body), "utf-8"
	if !utf8.Valid(body) {
		stored, encoding = base64.StdEncoding.EncodeToString(body), "base64"
	}
	digest := sha256.Sum256(body)
	return stored, encoding, hex.EncodeToString(digest[:])
}

// Run stores commit metadata and immutable per-commit selected-path observations for all
// newly discovered commits, then updates the compatibility snapshot for the current head.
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
	// Stop paging at the last successfully synchronized head. On first sync this
	// walks the reachable history; later syncs fetch only commits added since that head.
	knownHead := ""
	lookupErr := s.DB.QueryRowContext(ctx, `SELECT last_commit FROM repositories WHERE owner=? AND name=?`, r.Owner, r.Name).Scan(&knownHead)
	if lookupErr != nil && lookupErr != sql.ErrNoRows {
		return out, lookupErr
	}
	// Upgrade path: older releases stored commit metadata and only the latest
	// snapshot. If no commit has a completed historical ingestion marker, walk
	// the full reachable history once to backfill immutable per-commit observations.
	if knownHead != "" {
		var completed int
		if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM commit_ingestions WHERE repository_id=(SELECT id FROM repositories WHERE owner=? AND name=?)`, r.Owner, r.Name).Scan(&completed); err != nil {
			return out, err
		}
		if completed == 0 {
			knownHead = ""
		}
	}
	commits := make([]gh.Commit, 0, n)
	foundKnownHead := false
	const maxHistoryPages = 1000
	for page := 1; page <= maxHistoryPages; page++ {
		batch, pageErr := s.Source.CommitsPage(ctx, r.Owner, r.Name, branch, n, page)
		if pageErr != nil {
			return out, fmt.Errorf("list commits page %d: %w", page, pageErr)
		}
		for _, commit := range batch {
			commits = append(commits, commit)
			if knownHead != "" && commit.SHA == knownHead {
				foundKnownHead = true
				break
			}
		}
		if foundKnownHead || len(batch) < n {
			break
		}
		if page == maxHistoryPages {
			return out, fmt.Errorf("commit history exceeds safety limit (%d pages); refusing partial history", maxHistoryPages)
		}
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
		return out, fmt.Errorf("GitHub tree source returned an incomplete tree after fallback; refusing incomplete snapshot")
	}
	// Resolve the existing repository and identify commits whose immutable file
	// observations have not yet been materialized. New repositories have no ID yet.
	var existingRepoID int64
	repoLookupErr := s.DB.QueryRowContext(ctx, `SELECT id FROM repositories WHERE owner=? AND name=?`, r.Owner, r.Name).Scan(&existingRepoID)
	if repoLookupErr != nil && repoLookupErr != sql.ErrNoRows {
		return out, repoLookupErr
	}
	// Only use the previously synchronized head as the diff baseline when it
	// is still reachable and its historical ingestion is already complete.
	seedHistoricalBaseline := shouldSeedHistoricalBaseline(knownHead, foundKnownHead)
	knownCommits := map[string]bool{}
	if repoLookupErr == nil {
		knownCommits, err = commitKnownSet(ctx, s.DB, existingRepoID, commits)
		if err != nil {
			return out, err
		}
	}
	historical, err := s.buildHistoricalSnapshots(ctx, r, commits, knownCommits, seedHistoricalBaseline)
	if err != nil {
		return out, err
	}
	// Download and verify all changed current-head blobs before opening the
	// write transaction. Network latency must never hold SQLite's write lock.
	type downloadedFile struct {
		content, encoding, digest string
		size                      int
	}
	downloaded := make(map[string]downloadedFile)
	for _, entry := range tree.Tree {
		if entry.Type != "blob" || !selected(r, entry.Path) {
			continue
		}
		var oldSHA, oldState string
		lookupErr := s.DB.QueryRowContext(ctx, `SELECT sha,state FROM files WHERE repository_id=? AND path=? ORDER BY id DESC LIMIT 1`, existingRepoID, entry.Path).Scan(&oldSHA, &oldState)
		if lookupErr != nil && lookupErr != sql.ErrNoRows {
			return out, lookupErr
		}
		if lookupErr == nil && oldSHA == entry.SHA && oldState == "present" {
			continue
		}
		var encoded, encoding, responseSHA string
		if entry.Size > 512*1024 {
			blob, blobErr := s.Source.Blob(ctx, r.Owner, r.Name, entry.SHA)
			if blobErr != nil {
				return out, fmt.Errorf("download Git blob %s (%s): %w", entry.Path, entry.SHA, blobErr)
			}
			encoded, encoding, responseSHA = blob.Content, blob.Encoding, blob.SHA
		} else {
			content, fileErr := s.Source.File(ctx, r.Owner, r.Name, entry.Path, head.SHA)
			if fileErr != nil {
				return out, fmt.Errorf("download %s: %w", entry.Path, fileErr)
			}
			encoded, encoding, responseSHA = content.Content, content.Encoding, content.SHA
		}
		body, decodeErr := decodeGitContent(encoded, encoding)
		if decodeErr != nil {
			return out, fmt.Errorf("decode %s: %w", entry.Path, decodeErr)
		}
		if err := verifyGitBlob(entry.SHA, body); err != nil {
			return out, fmt.Errorf("verify %s: %w", entry.Path, err)
		}
		if entry.Size >= 0 && int64(len(body)) != entry.Size {
			return out, fmt.Errorf("verify %s: blob size %d does not match Git tree size %d", entry.Path, len(body), entry.Size)
		}
		if responseSHA != "" && !strings.EqualFold(responseSHA, entry.SHA) {
			return out, fmt.Errorf("verify %s: GitHub returned blob SHA %s, expected %s", entry.Path, responseSHA, entry.SHA)
		}
		stored, storedEncoding, contentSHA256 := encodeStoredContent(body)
		downloaded[entry.Path] = downloadedFile{content: stored, encoding: storedEncoding, digest: contentSHA256, size: len(body)}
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
	for _, commit := range commits {
		committedAt := ""
		if !commit.CommitData.Author.Date.IsZero() {
			committedAt = commit.CommitData.Author.Date.UTC().Format(time.RFC3339Nano)
		}
		if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO commits(repository_id,sha,message,author,committed_at,observed_at) VALUES(?,?,?,?,?,?)`, repoID, commit.SHA, commit.CommitData.Message, commit.CommitData.Author.Name, committedAt, now); err != nil {
			return out, fmt.Errorf("store commit %s: %w", commit.SHA, err)
		}
	}
	out.HistoricalCommits = len(commits)
	if err = persistHistoricalSnapshots(ctx, tx, repoID, historical, now); err != nil {
		return out, fmt.Errorf("persist historical file observations: %w", err)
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
		file, ok := downloaded[entry.Path]
		if !ok {
			return out, fmt.Errorf("verified download for changed path %s is missing", entry.Path)
		}
		if _, e = tx.ExecContext(ctx, `INSERT OR IGNORE INTO files(repository_id,path,sha,size,content,commit_sha,state,observed_at,content_encoding,content_sha256) VALUES(?,?,?,?,?,?, 'present',?,?,?)`, repoID, entry.Path, entry.SHA, file.size, file.content, head.SHA, now, file.encoding, file.digest); e != nil {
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
	// Compare configured upstream/fork relations after both repository snapshots
	// are durable. A missing counterpart is treated as pending and retried when
	// either side is synchronized again.
	if _, compareErr := s.CompareRelatedRepositories(ctx, r.Owner, r.Name); compareErr != nil {
		return out, fmt.Errorf("compare configured upstream/fork snapshots: %w", compareErr)
	}
	return out, nil
}

// shouldSeedHistoricalBaseline prevents a current-head compatibility snapshot
// from being mistaken for the starting state when a legacy database is backfilled
// from the beginning of history or when the branch was force-pushed.
func shouldSeedHistoricalBaseline(storedHead string, foundStoredHead bool) bool {
	return storedHead != "" && foundStoredHead
}
