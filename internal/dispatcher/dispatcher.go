// Package dispatcher delivers durable SQLite outbox records to Redis/Asynq.
package dispatcher

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"time"

	"git.cherryon.art/cherrygit/sngvy-intel/internal/queue"
	"git.cherryon.art/cherrygit/sngvy-intel/internal/store"
)

type Dispatcher struct {
	Store        *store.Store
	Queue        *queue.Client
	Owner        string
	MaxRetry     int
	PollInterval time.Duration
	Lease        time.Duration
}

func New(s *store.Store, q *queue.Client) *Dispatcher {
	return &Dispatcher{Store: s, Queue: q, Owner: fmt.Sprintf("dispatcher-%d", os.Getpid()), MaxRetry: 8, PollInterval: 750 * time.Millisecond, Lease: 30 * time.Second}
}

func (d *Dispatcher) Run(ctx context.Context) error {
	if d.Store == nil || d.Queue == nil {
		return errors.New("dispatcher requires store and queue")
	}
	if d.Owner == "" {
		d.Owner = fmt.Sprintf("dispatcher-%d", os.Getpid())
	}
	interval := d.PollInterval
	if interval <= 0 {
		interval = time.Second
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		worked, err := d.DispatchOne(ctx)
		if err != nil {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(interval):
			}
			continue
		}
		if !worked {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(interval):
			}
		}
	}
}

func (d *Dispatcher) DispatchOne(ctx context.Context) (bool, error) {
	lease := d.Lease
	if lease <= 0 {
		lease = 30 * time.Second
	}
	id, jobID, taskType, payload, err := d.Store.LeaseOutbox(ctx, d.Owner, lease)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	queueName := queueNameFor(taskType)
	err = d.Queue.EnqueueTask(ctx, taskType, []byte(payload), queueName, jobID, d.MaxRetry)
	if err != nil {
		delay := time.Second << minOutboxAttempts(ctx, d.Store, id)
		if delay > 5*time.Minute {
			delay = 5 * time.Minute
		}
		_, releaseErr := d.Store.FailOutbox(context.Background(), id, d.Owner, err.Error(), time.Now().Add(delay), 12)
		if releaseErr != nil {
			return true, fmt.Errorf("enqueue failed: %v; release/dead-letter failed: %w", err, releaseErr)
		}
		return true, err
	}
	if err = d.Store.DeliverOutbox(ctx, id, d.Owner, jobID); err != nil {
		// Redis may already contain the task. Lease expiry will retry with the same TaskID.
		return true, fmt.Errorf("task enqueued but outbox acknowledgement failed: %w", err)
	}
	return true, nil
}

func queueNameFor(taskType string) string {
	switch taskType {
	case queue.TaskGitHubSync:
		return "github"
	case queue.TaskAnalysisRun:
		return "analysis"
	case "crowdsec:stage":
		return "crowdsec"
	case "integration:poll":
		return "integrations"
	case "maintenance:run":
		return "maintenance"
	case "notification:send":
		return "notifications"
	default:
		return "default"
	}
}

func minOutboxAttempts(ctx context.Context, s *store.Store, id int64) uint {
	var n int
	if s.DB.QueryRowContext(ctx, `SELECT attempts FROM outbox WHERE id=?`, id).Scan(&n) != nil || n < 1 {
		return 0
	}
	if n > 8 {
		n = 8
	}
	return uint(n - 1)
}
