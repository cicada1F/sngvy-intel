package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

const (
	TaskGitHubSync  = "github:sync"
	TaskAnalysisRun = "analysis:run"
)

type GitHubSyncPayload struct {
	Owner   string `json:"owner"`
	Repo    string `json:"repo"`
	Branch  string `json:"branch"`
	Profile string `json:"profile"`
}

type AnalysisPayload struct {
	Owner         string `json:"owner"`
	Repo          string `json:"repo"`
	Profile       string `json:"profile"`
	Semantics     string `json:"semantics"`
	TriggerCommit string `json:"trigger_commit"`
}
type Client struct {
	Asynq     *asynq.Client
	Redis     *redis.Client
	Namespace string
}

func New(address, password string, db int, namespace string) (*Client, error) {
	// Connections are lazy: API/job acceptance must remain available while Redis is down.
	r := redis.NewClient(&redis.Options{Addr: address, Password: password, DB: db})
	return &Client{Asynq: asynq.NewClient(asynq.RedisClientOpt{Addr: address, Password: password, DB: db}), Redis: r, Namespace: namespace}, nil
}
func (c *Client) Close() error {
	e := c.Asynq.Close()
	r := c.Redis.Close()
	if e != nil {
		return e
	}
	return r
}

// EnqueueTask preserves the durable SQLite job ID as the Asynq task ID.
// A duplicate delivery after a dispatcher crash is therefore rejected by Asynq's TaskID uniqueness.
func (c *Client) EnqueueTask(ctx context.Context, taskType string, payload []byte, queueName, taskID string, maxRetry int) error {
	if taskType == "" || queueName == "" || taskID == "" {
		return fmt.Errorf("task type, queue and task ID are required")
	}
	_, err := c.Asynq.EnqueueContext(ctx, asynq.NewTask(taskType, payload),
		asynq.Queue(queueName), asynq.TaskID(taskID), asynq.MaxRetry(maxRetry))
	// The dispatcher may crash after Redis accepted the task but before SQLite
	// acknowledged delivery. A TaskID conflict is the expected replay signal.
	if errors.Is(err, asynq.ErrTaskIDConflict) {
		return nil
	}
	return err
}

func Marshal(v any) ([]byte, error) { return json.Marshal(v) }

func (c *Client) EnqueueGitHubSync(p GitHubSyncPayload, maxRetry int) (string, error) {
	b, e := json.Marshal(p)
	if e != nil {
		return "", e
	}
	id := fmt.Sprintf("legacy-%d", time.Now().UnixNano())
	e = c.EnqueueTask(context.Background(), TaskGitHubSync, b, "github", id, maxRetry)
	if e != nil {
		return "", e
	}
	return id, nil
}
