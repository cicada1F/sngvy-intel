package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// AcceptJob atomically persists the job, its first state event, idempotency key,
// outbox delivery request and audit record. Redis is deliberately not contacted here.
func (s *Store) AcceptJob(ctx context.Context, id, taskType, payload, idempotencyKey, actor, target string) error {
	if id == "" || taskType == "" || idempotencyKey == "" {
		return errors.New("job id, task type and idempotency key are required")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT INTO jobs(id,task_type,payload,state,created_at,updated_at) VALUES(?,?,?,'accepted',?,?)`, id, taskType, payload, now, now); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO job_events(job_id,from_state,to_state,created_at) VALUES(?,'','accepted',?)`, id, now); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO idempotency_keys(key,job_id,created_at) VALUES(?,?,?)`, idempotencyKey, id, now); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO outbox(job_id,idempotency_key,task_type,payload,state,next_attempt_at,created_at) VALUES(?,?,?,?,'pending',?,?)`, id, idempotencyKey, taskType, payload, now, now); err != nil {
		return err
	}
	details, err := json.Marshal(map[string]string{"job_id": id, "task_type": taskType})
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_log(actor,action,target,details,result,created_at) VALUES(?,?,?,?,?,?)`, actor, "job.accept", target, string(details), "accepted", now); err != nil {
		return err
	}
	return tx.Commit()
}

// AcceptJobIdempotent accepts a durable job once for the supplied key. If the
// key already exists, it returns the original job ID; this makes stage handoff
// safe when a worker retries after enqueueing the next stage but before its own
// completion acknowledgement.
func (s *Store) AcceptJobIdempotent(ctx context.Context, id, taskType, payload, idempotencyKey, actor, target string) (string, error) {
	if id == "" || taskType == "" || idempotencyKey == "" {
		return "", errors.New("job id, task type and idempotency key are required")
	}
	existing, found, err := s.lookupIdempotentJob(ctx, taskType, payload, idempotencyKey)
	if err != nil {
		return "", err
	}
	if found {
		return existing, nil
	}
	if err := s.AcceptJob(ctx, id, taskType, payload, idempotencyKey, actor, target); err != nil {
		// Another process may have won the unique-key race. Return its durable
		// job only when the exact key now exists with the same task and payload.
		existing, found, lookupErr := s.lookupIdempotentJob(ctx, taskType, payload, idempotencyKey)
		if lookupErr == nil && found {
			return existing, nil
		}
		if lookupErr != nil {
			return "", fmt.Errorf("accept job: %v; inspect idempotency key: %w", err, lookupErr)
		}
		return "", err
	}
	return id, nil
}

func (s *Store) lookupIdempotentJob(ctx context.Context, taskType, payload, key string) (string, bool, error) {
	var jobID, existingType, existingPayload string
	err := s.DB.QueryRowContext(ctx, `SELECT i.job_id,j.task_type,j.payload FROM idempotency_keys i JOIN jobs j ON j.id=i.job_id WHERE i.key=?`, key).Scan(&jobID, &existingType, &existingPayload)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if existingType != taskType || existingPayload != payload {
		return "", false, fmt.Errorf("idempotency key %q is already bound to a different task or payload", key)
	}
	return jobID, true, nil
}

// LeaseOutbox returns one due row and atomically assigns a short lease.
func (s *Store) LeaseOutbox(ctx context.Context, owner string, lease time.Duration) (id int64, jobID, taskType, payload string, err error) {
	if owner == "" || lease <= 0 {
		err = errors.New("owner and positive lease are required")
		return
	}
	tx, e := s.DB.BeginTx(ctx, nil)
	if e != nil {
		err = e
		return
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	nowText := now.Format(time.RFC3339Nano)
	until := now.Add(lease).Format(time.RFC3339Nano)
	e = tx.QueryRowContext(ctx, `SELECT id,job_id,task_type,payload FROM outbox WHERE (state='pending' AND next_attempt_at<=?) OR (state='dispatching' AND lease_until<?) ORDER BY id LIMIT 1`, nowText, nowText).Scan(&id, &jobID, &taskType, &payload)
	if e != nil {
		err = e
		return
	}
	res, e := tx.ExecContext(ctx, `UPDATE outbox SET state='dispatching',lease_owner=?,lease_until=?,attempts=attempts+1 WHERE id=? AND ((state='pending' AND next_attempt_at<=?) OR (state='dispatching' AND lease_until<?))`, owner, until, id, nowText, nowText)
	if e != nil {
		err = e
		return
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		err = sql.ErrNoRows
		return
	}
	if e = tx.Commit(); e != nil {
		err = e
		return
	}
	return
}

func (s *Store) MarkOutboxDelivered(ctx context.Context, id int64, owner string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := s.DB.ExecContext(ctx, `UPDATE outbox SET state='delivered',delivered_at=?,lease_owner='',lease_until=NULL,last_error='' WHERE id=? AND state='dispatching' AND lease_owner=?`, now, id, owner)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) ReleaseOutbox(ctx context.Context, id int64, owner, message string, retryAt time.Time) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE outbox SET state='pending',next_attempt_at=?,lease_owner='',lease_until=NULL,last_error=? WHERE id=? AND state='dispatching' AND lease_owner=?`, retryAt.UTC().Format(time.RFC3339Nano), message, id, owner)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return sql.ErrNoRows
	}
	return nil
}

// NewJobID creates a collision-resistant identifier without an external dependency.
func NewJobID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// MarkOutboxDelivered and the durable job transition are committed together.
func (s *Store) DeliverOutbox(ctx context.Context, id int64, owner, jobID string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE outbox SET state='delivered',delivered_at=?,lease_owner='',lease_until=NULL,last_error='' WHERE id=? AND state='dispatching' AND lease_owner=?`, now, id, owner)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return sql.ErrNoRows
	}
	res, err = tx.ExecContext(ctx, `UPDATE jobs SET state='queued',updated_at=? WHERE id=? AND state IN ('accepted','dispatching')`, now, jobID)
	if err != nil {
		return err
	}
	n, _ = res.RowsAffected()
	if n == 1 {
		if _, err = tx.ExecContext(ctx, `INSERT INTO job_events(job_id,from_state,to_state,created_at) VALUES(?,'accepted','queued',?)`, jobID, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// FailOutbox records a failed delivery attempt. Once the configured limit is
// reached, both the outbox row and durable job move to dead_letter atomically.
func (s *Store) FailOutbox(ctx context.Context, id int64, owner, message string, retryAt time.Time, maxAttempts int) (bool, error) {
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var jobID string
	var attempts int
	if err = tx.QueryRowContext(ctx, `SELECT job_id,attempts FROM outbox WHERE id=? AND state='dispatching' AND lease_owner=?`, id, owner).Scan(&jobID, &attempts); err != nil {
		return false, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	dead := attempts >= maxAttempts
	if dead {
		_, err = tx.ExecContext(ctx, `UPDATE outbox SET state='dead_letter',lease_owner='',lease_until=NULL,last_error=? WHERE id=? AND state='dispatching' AND lease_owner=?`, message, id, owner)
		if err != nil {
			return false, err
		}
		var previous string
		if err = tx.QueryRowContext(ctx, `SELECT state FROM jobs WHERE id=?`, jobID).Scan(&previous); err != nil {
			return false, err
		}
		if previous != "dead_letter" && previous != "succeeded" && previous != "cancelled" {
			if _, err = tx.ExecContext(ctx, `UPDATE jobs SET state='dead_letter',error=?,updated_at=? WHERE id=?`, message, now, jobID); err != nil {
				return false, err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO job_events(job_id,from_state,to_state,error_class,message,created_at) VALUES(?,?,'dead_letter','dispatch',?,?)`, jobID, previous, message, now); err != nil {
				return false, err
			}
		}
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE outbox SET state='pending',next_attempt_at=?,lease_owner='',lease_until=NULL,last_error=? WHERE id=? AND state='dispatching' AND lease_owner=?`, retryAt.UTC().Format(time.RFC3339Nano), message, id, owner)
		if err != nil {
			return false, err
		}
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return dead, nil
}

// FailJobAttempt stores the worker failure and distinguishes retryable attempts
// from the final Asynq attempt. It never reopens a terminal job.
func (s *Store) FailJobAttempt(ctx context.Context, id, message string, retryCount, maxRetry int) error {
	return s.failJobAttempt(ctx, id, "", message, retryCount, maxRetry)
}

// FailJobAttemptOwned only records a failure if the caller still owns the
// durable execution lease, preventing an expired worker from overwriting a
// newer worker's state.
func (s *Store) FailJobAttemptOwned(ctx context.Context, id, owner, message string, retryCount, maxRetry int) error {
	if owner == "" {
		return errors.New("execution owner is required")
	}
	return s.failJobAttempt(ctx, id, owner, message, retryCount, maxRetry)
}

func (s *Store) failJobAttempt(ctx context.Context, id, owner, message string, retryCount, maxRetry int) error {
	if id == "" {
		return nil
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if owner != "" {
		var currentOwner, leaseUntil string
		if err = tx.QueryRowContext(ctx, `SELECT owner,lease_until FROM job_executions WHERE job_id=?`, id).Scan(&currentOwner, &leaseUntil); err != nil {
			return err
		}
		if currentOwner != owner || leaseUntil < time.Now().UTC().Format(time.RFC3339Nano) {
			return ErrExecutionLeaseLost
		}
	}
	var previous string
	if err = tx.QueryRowContext(ctx, `SELECT state FROM jobs WHERE id=?`, id).Scan(&previous); err != nil {
		return err
	}
	if previous == "succeeded" || previous == "failed" || previous == "dead_letter" || previous == "cancelled" {
		return tx.Commit()
	}
	next := "retry_wait"
	class := "worker"
	if retryCount >= maxRetry {
		next = "dead_letter"
		class = "worker_final"
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = tx.ExecContext(ctx, `UPDATE jobs SET state=?,error=?,updated_at=? WHERE id=?`, next, message, now, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO job_events(job_id,from_state,to_state,attempt,error_class,message,created_at) VALUES(?,?,?,?,?,?,?)`, id, previous, next, retryCount+1, class, message, now); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM job_executions WHERE job_id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}
