package worker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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
	m.HandleFunc(queue.TaskAnalysisRun, h.runAnalysis)
	return m
}

func (h *Handler) syncRepo(ctx context.Context, t *asynq.Task) error {
	return h.runDurableTask(ctx, t, func(workCtx context.Context) error {
		var p queue.GitHubSyncPayload
		if err := json.Unmarshal(t.Payload(), &p); err != nil {
			return fmt.Errorf("decode GitHub sync task: %w", err)
		}
		if p.Owner == "" || p.Repo == "" {
			return fmt.Errorf("GitHub sync task requires owner and repo")
		}
		return h.SyncRepository(workCtx, p)
	})
}

func (h *Handler) runAnalysis(ctx context.Context, t *asynq.Task) error {
	return h.runDurableTask(ctx, t, func(workCtx context.Context) error {
		var p queue.AnalysisPayload
		if err := json.Unmarshal(t.Payload(), &p); err != nil {
			return fmt.Errorf("decode analysis task: %w", err)
		}
		if p.Owner == "" || p.Repo == "" || p.TriggerCommit == "" {
			return fmt.Errorf("analysis task requires owner, repo and trigger_commit")
		}
		return h.RunAnalysis(workCtx, p)
	})
}

// runDurableTask owns the SQLite execution lease for either pipeline stage.
// A task cannot complete or overwrite state after another worker reclaims it.
func (h *Handler) runDurableTask(ctx context.Context, t *asynq.Task, run func(context.Context) error) error {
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
	if err := run(workCtx); err != nil {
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

func (h *Handler) manifestFor(owner, repo string) (config.Repo, error) {
	for _, candidate := range h.Cfg.GitHub.Repos {
		if candidate.Owner == owner && candidate.Name == repo {
			return candidate, nil
		}
	}
	return config.Repo{}, fmt.Errorf("repository %s/%s is not present in the configured manifest", owner, repo)
}

func (h *Handler) SyncRepository(ctx context.Context, p queue.GitHubSyncPayload) error {
	manifest, err := h.manifestFor(p.Owner, p.Repo)
	if err != nil {
		return err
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
	syncResult, err := syncer.Run(ctx, githubsync.Repository{
		Owner: manifest.Owner, Name: manifest.Name, Branch: branch, Profile: profile,
		Upstream: manifest.Upstream, Include: manifest.Include, Exclude: manifest.Exclude,
	})
	if err != nil {
		return fmt.Errorf("sync %s/%s: %w", p.Owner, p.Repo, err)
	}
	if syncResult.Commit == "" {
		return fmt.Errorf("sync %s/%s returned an empty head commit", p.Owner, p.Repo)
	}
	payload, err := json.Marshal(queue.AnalysisPayload{Owner: manifest.Owner, Repo: manifest.Name, Profile: profile, Semantics: manifest.Semantics, TriggerCommit: syncResult.Commit})
	if err != nil {
		return err
	}
	jobID, err := store.NewJobID()
	if err != nil {
		return err
	}
	policyDigest := sha256.Sum256([]byte(manifest.Semantics))
	idempotencyKey := fmt.Sprintf("analysis:%s/%s:%s:%s:%s:%s", manifest.Owner, manifest.Name, syncResult.Commit, profile, analysis.AnalyzerVersion, hex.EncodeToString(policyDigest[:8]))
	if _, err := h.Store.AcceptJobIdempotent(ctx, jobID, queue.TaskAnalysisRun, string(payload), idempotencyKey, "github-sync-worker", manifest.Owner+"/"+manifest.Name); err != nil {
		return fmt.Errorf("schedule analysis for %s/%s at %s: %w", p.Owner, p.Repo, syncResult.Commit, err)
	}
	return nil
}

func (h *Handler) RunAnalysis(ctx context.Context, p queue.AnalysisPayload) error {
	manifest, err := h.manifestFor(p.Owner, p.Repo)
	if err != nil {
		return err
	}
	profile := p.Profile
	if profile == "" {
		profile = manifest.Profile
	}
	semantics := p.Semantics
	if semantics == "" {
		semantics = manifest.Semantics
	}
	if _, err := analysis.AnalyzePending(ctx, h.Store.DB, manifest.Owner, manifest.Name, profile, semantics); err != nil {
		return fmt.Errorf("analyze %s/%s: %w", p.Owner, p.Repo, err)
	}
	if manifest.Owner == "sngvy" && manifest.Name == "RussianSubnetsHandbook" && hasOutput(manifest.Outputs, "network-ranges-ipv4") && hasOutput(manifest.Outputs, "network-ranges-ipv6") {
		if err := analysis.ExportNetworkRangeArtifacts(ctx, h.Store.DB, filepath.Join("output", "network-ranges")); err != nil {
			return fmt.Errorf("export RussianSubnetsHandbook artifacts: %w", err)
		}
	}
	if manifest.Name == "traffic-guard" {
		if _, err := analysis.AnalyzeTrafficGuardComparison(ctx, h.Store.DB); err != nil {
			return fmt.Errorf("analyze traffic-guard upstream/fork differences: %w", err)
		}
		if _, err := analysis.AnalyzeTrafficGuardASTComparison(ctx, h.Store.DB); err != nil {
			return fmt.Errorf("analyze traffic-guard Go AST differences: %w", err)
		}
	}
	return nil
}

func hasOutput(outputs []string, target string) bool {
	for _, output := range outputs {
		if output == target {
			return true
		}
	}
	return false
}
