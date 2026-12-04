package worker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"git.cherryon.art/cherrygit/sngvy-intel/internal/config"
	gh "git.cherryon.art/cherrygit/sngvy-intel/internal/github"
	"git.cherryon.art/cherrygit/sngvy-intel/internal/intel"
	"git.cherryon.art/cherrygit/sngvy-intel/internal/queue"
	"git.cherryon.art/cherrygit/sngvy-intel/internal/store"
	"github.com/hibiken/asynq"
)

type Handler struct {
	Cfg    config.Config
	Store  *store.Store
	GitHub *gh.Client
}

func (h *Handler) Mux() *asynq.ServeMux {
	m := asynq.NewServeMux()
	m.HandleFunc(queue.TaskGitHubSync, h.syncRepo)
	return m
}
func (h *Handler) syncRepo(ctx context.Context, t *asynq.Task) error {
	taskID, ok := asynq.GetTaskID(ctx)
	if !ok || taskID == "" {
		return fmt.Errorf("Asynq task is missing durable task ID")
	}
	ownerID, err := store.NewJobID()
	if err != nil {
		return err
	}
	owner := fmt.Sprintf("worker-%d-%s", os.Getpid(), ownerID)
	claimed, err := h.Store.ClaimJobExecution(ctx, taskID, owner, 2*time.Minute)
	if err != nil {
		return fmt.Errorf("claim durable job execution: %w", err)
	}
	if !claimed {
		// Another live worker owns this delivery, or the job is already terminal.
		return nil
	}
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	heartbeatDone := make(chan struct{})
	heartbeatStop := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-heartbeatStop:
				return
			case <-workCtx.Done():
				return
			case <-ticker.C:
				if renewErr := h.Store.RenewJobExecution(workCtx, taskID, owner, 2*time.Minute); renewErr != nil {
					cancel()
					return
				}
			}
		}
	}()
	stopHeartbeat := func() {
		close(heartbeatStop)
		<-heartbeatDone
	}
	var p queue.GitHubSyncPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		h.recordFailure(ctx, taskID, owner, err)
		stopHeartbeat()
		return fmt.Errorf("decode task: %w", err)
	}
	if p.Owner == "" || p.Repo == "" {
		err := fmt.Errorf("GitHub sync task requires owner and repo")
		h.recordFailure(ctx, taskID, owner, err)
		stopHeartbeat()
		return err
	}
	if err := h.SyncRepository(workCtx, p); err != nil {
		h.recordFailure(ctx, taskID, owner, err)
		stopHeartbeat()
		return err
	}
	stopHeartbeat()
	if err := workCtx.Err(); err != nil {
		return fmt.Errorf("job execution cancelled after lease loss: %w", err)
	}
	return h.Store.CompleteJobExecution(ctx, taskID, owner)
}

func (h *Handler) recordFailure(ctx context.Context, taskID, owner string, cause error) {
	retryCount, _ := asynq.GetRetryCount(ctx)
	maxRetry, _ := asynq.GetMaxRetry(ctx)
	if maxRetry < 0 {
		maxRetry = 0
	}
	_ = h.Store.FailJobAttemptOwned(context.Background(), taskID, owner, cause.Error(), retryCount, maxRetry)
}
func (h *Handler) SyncRepository(ctx context.Context, p queue.GitHubSyncPayload) error {
	if p.Branch == "auto" {
		repository, err := h.GitHub.Repo(ctx, p.Owner, p.Repo)
		if err != nil {
			return fmt.Errorf("resolve default branch for %s/%s: %w", p.Owner, p.Repo, err)
		}
		p.Branch = repository.DefaultBranch
		if p.Branch == "" {
			return fmt.Errorf("GitHub returned an empty default branch for %s/%s", p.Owner, p.Repo)
		}
	}
	commits, e := h.GitHub.Commits(ctx, p.Owner, p.Repo, p.Branch, 100)
	if e != nil {
		return e
	}
	if len(commits) == 0 {
		return fmt.Errorf("repository has no commits")
	}
	latest := commits[0]
	tree, e := h.GitHub.Tree(ctx, p.Owner, p.Repo, latest.SHA)
	if e != nil {
		return e
	}
	if tree.Truncated {
		return fmt.Errorf("GitHub returned a truncated tree for %s/%s; refusing an incomplete reconciliation", p.Owner, p.Repo)
	}
	var repoID int64
	e = h.Store.DB.QueryRowContext(ctx, `INSERT INTO repositories(owner,name,branch,profile,upstream,last_commit,last_synced_at) VALUES(?,?,?,?,?,?,?) ON CONFLICT(owner,name) DO UPDATE SET branch=excluded.branch,profile=excluded.profile,last_commit=excluded.last_commit,last_synced_at=excluded.last_synced_at RETURNING id`, p.Owner, p.Repo, p.Branch, p.Profile, "", latest.SHA, time.Now().UTC().Format(time.RFC3339Nano)).Scan(&repoID)
	if e != nil {
		return e
	}
	for _, commit := range commits {
		committedAt := ""
		if !commit.CommitData.Author.Date.IsZero() {
			committedAt = commit.CommitData.Author.Date.UTC().Format(time.RFC3339Nano)
		}
		_, e = h.Store.DB.ExecContext(ctx, `INSERT OR IGNORE INTO commits(repository_id,sha,message,author,committed_at,observed_at) VALUES(?,?,?,?,?,?)`, repoID, commit.SHA, commit.CommitData.Message, commit.CommitData.Author.Name, committedAt, time.Now().UTC().Format(time.RFC3339Nano))
		if e != nil {
			return e
		}
	}
	present := make(map[string]bool)
	for _, entry := range tree.Tree {
		if entry.Type != "blob" || !allowedPath(entry.Path) {
			continue
		}
		present[entry.Path] = true
		if entry.Size > 512*1024 {
			continue
		}
		var existing string
		err := h.Store.DB.QueryRowContext(ctx, `SELECT sha FROM files WHERE repository_id=? AND path=? ORDER BY id DESC LIMIT 1`, repoID, entry.Path).Scan(&existing)
		if err == nil && existing == entry.SHA {
			continue
		}
		file, err := h.GitHub.File(ctx, p.Owner, p.Repo, entry.Path, latest.SHA)
		if err != nil {
			return fmt.Errorf("fetch %s/%s:%s: %w", p.Owner, p.Repo, entry.Path, err)
		}
		content := file.Content
		if file.Encoding == "base64" {
			raw, decErr := base64.StdEncoding.DecodeString(strings.ReplaceAll(content, "\n", ""))
			if decErr != nil {
				return fmt.Errorf("decode %s/%s:%s: %w", p.Owner, p.Repo, entry.Path, decErr)
			}
			content = string(raw)
		}
		if len(content) > 512*1024 {
			continue
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		_, err = h.Store.DB.ExecContext(ctx, `INSERT OR IGNORE INTO files(repository_id,path,sha,size,content,commit_sha,state,observed_at) VALUES(?,?,?,?,?,?,?,?)`, repoID, entry.Path, entry.SHA, entry.Size, content, latest.SHA, "present", now)
		if err != nil {
			return err
		}
		for _, ind := range intel.Extract(content) {
			var id int64
			err = h.Store.DB.QueryRowContext(ctx, `INSERT INTO indicators(kind,value,direction,confidence,first_seen,last_seen) VALUES(?,?,?,?,?,?) ON CONFLICT(kind,value,direction) DO UPDATE SET last_seen=excluded.last_seen RETURNING id`, ind.Kind, ind.Value, ind.Direction, ind.Confidence, now, now).Scan(&id)
			if err != nil {
				return err
			}
			_, err = h.Store.DB.ExecContext(ctx, `INSERT OR IGNORE INTO provenance(indicator_id,repository_id,file_path,commit_sha,observed_at) VALUES(?,?,?,?,?)`, id, repoID, entry.Path, latest.SHA, now)
			if err != nil {
				return err
			}
		}
	}
	rows, err := h.Store.DB.QueryContext(ctx, `SELECT f.path FROM files f JOIN (SELECT path,MAX(id) AS latest_id FROM files WHERE repository_id=? GROUP BY path) latest ON latest.latest_id=f.id WHERE f.state='present'`, repoID)
	if err != nil {
		return err
	}
	var deleted []string
	for rows.Next() {
		var path string
		if err = rows.Scan(&path); err != nil {
			rows.Close()
			return err
		}
		if !present[path] {
			deleted = append(deleted, path)
		}
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, path := range deleted {
		now := time.Now().UTC().Format(time.RFC3339Nano)
		if _, err = h.Store.DB.ExecContext(ctx, `INSERT OR IGNORE INTO files(repository_id,path,sha,size,content,commit_sha,state,observed_at) VALUES(?,?,?,?,?,?,?,?)`, repoID, path, "", 0, "", latest.SHA, "deleted", now); err != nil {
			return err
		}
	}
	return nil
}
func allowedPath(p string) bool {
	lower := strings.ToLower(p)
	for _, bad := range []string{"vendor/", "node_modules/", ".git/", "dist/", "build/"} {
		if strings.Contains(lower, bad) {
			return false
		}
	}
	ext := []string{".go", ".py", ".sh", ".bash", ".conf", ".yaml", ".yml", ".json", ".toml", ".txt", ".md", ".list", ".rules", ".service", ".timer"}
	for _, x := range ext {
		if strings.HasSuffix(lower, x) {
			return true
		}
	}
	return false
}
