package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"git.cherryon.art/cherrygit/sngvy-intel/internal/analysis"
	"git.cherryon.art/cherrygit/sngvy-intel/internal/config"
	gh "git.cherryon.art/cherrygit/sngvy-intel/internal/github"
	"git.cherryon.art/cherrygit/sngvy-intel/internal/githubsync"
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
	var manifest config.Repo
	found := false
	for _, candidate := range h.Cfg.GitHub.Repos {
		if candidate.Owner == p.Owner && candidate.Name == p.Repo {
			manifest = candidate
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("repository %s/%s is not present in the configured manifest", p.Owner, p.Repo)
	}
	branch := p.Branch
	if branch == "" {
		branch = manifest.Branch
	}
	profile := p.Profile
	if profile == "" {
		profile = manifest.Profile
	}
	syncer := githubsync.Syncer{DB: h.Store.DB, Source: h.GitHub, PerPage: h.Cfg.GitHub.PerPage}
	_, err := syncer.Run(ctx, githubsync.Repository{
		Owner: manifest.Owner, Name: manifest.Name, Branch: branch, Profile: profile,
		Upstream: manifest.Upstream, Include: manifest.Include, Exclude: manifest.Exclude,
	})
	if err != nil {
		return fmt.Errorf("sync %s/%s: %w", p.Owner, p.Repo, err)
	}
	// Initial analysis is deliberately attached to the durable repository task.
	// The analysis package is independently callable and can move to a dedicated
	// queue once the stage-specific worker topology is introduced.
	if _, err := analysis.AnalyzePending(ctx, h.Store.DB, manifest.Owner, manifest.Name, profile, manifest.Semantics); err != nil {
		return fmt.Errorf("analyze %s/%s: %w", p.Owner, p.Repo, err)
	}
	return nil
}
