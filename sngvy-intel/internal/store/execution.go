package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

var ErrExecutionLeaseLost = errors.New("job execution lease lost")

// ClaimJobExecution provides a durable, cross-process execution claim. A live
// claim suppresses duplicate Asynq deliveries; an expired claim is recoverable.
func (s *Store) ClaimJobExecution(ctx context.Context, jobID, owner string, lease time.Duration) (bool, error) {
	if jobID == "" || owner == "" || lease <= 0 {
		return false, errors.New("job ID, owner and positive lease are required")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var state string
	if err = tx.QueryRowContext(ctx, `SELECT state FROM jobs WHERE id=?`, jobID).Scan(&state); err != nil {
		return false, err
	}
	if state == "succeeded" || state == "failed" || state == "dead_letter" || state == "cancelled" {
		return false, nil
	}
	now := time.Now().UTC()
	nowText := now.Format("2006-01-02T15:04:05.000000000Z")
	until := now.Add(lease).Format("2006-01-02T15:04:05.000000000Z")
	res, err := tx.ExecContext(ctx, `INSERT INTO job_executions(job_id,owner,lease_until,attempts,heartbeat_at) VALUES(?,?,?,?,?) ON CONFLICT(job_id) DO UPDATE SET owner=excluded.owner,lease_until=excluded.lease_until,attempts=job_executions.attempts+1,heartbeat_at=excluded.heartbeat_at WHERE job_executions.lease_until<?`, jobID, owner, until, 1, nowText, nowText)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n != 1 {
		return false, nil
	}
	if state != "running" {
		if _, err = tx.ExecContext(ctx, `UPDATE jobs SET state='running',error='',updated_at=? WHERE id=?`, nowText, jobID); err != nil {
			return false, err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO job_events(job_id,from_state,to_state,worker,created_at) VALUES(?,?,'running',?,?)`, jobID, state, owner, nowText); err != nil {
			return false, err
		}
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) RenewJobExecution(ctx context.Context, jobID, owner string, lease time.Duration) error {
	if lease <= 0 {
		return errors.New("positive lease is required")
	}
	now := time.Now().UTC()
	res, err := s.DB.ExecContext(ctx, `UPDATE job_executions SET lease_until=?,heartbeat_at=? WHERE job_id=? AND owner=? AND lease_until>=?`, now.Add(lease).Format("2006-01-02T15:04:05.000000000Z"), now.Format("2006-01-02T15:04:05.000000000Z"), jobID, owner, now.Format("2006-01-02T15:04:05.000000000Z"))
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return ErrExecutionLeaseLost
	}
	return nil
}

func (s *Store) CompleteJobExecution(ctx context.Context, jobID, owner string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current, leaseUntil string
	if err = tx.QueryRowContext(ctx, `SELECT owner,lease_until FROM job_executions WHERE job_id=?`, jobID).Scan(&current, &leaseUntil); err != nil {
		return err
	}
	if current != owner || leaseUntil < time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z") {
		return ErrExecutionLeaseLost
	}
	var previous string
	if err = tx.QueryRowContext(ctx, `SELECT state FROM jobs WHERE id=?`, jobID).Scan(&previous); err != nil {
		return err
	}
	if previous == "succeeded" {
		return tx.Commit()
	}
	if previous == "dead_letter" || previous == "failed" || previous == "cancelled" {
		return ErrExecutionLeaseLost
	}
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z")
	if _, err = tx.ExecContext(ctx, `UPDATE jobs SET state='succeeded',error='',updated_at=? WHERE id=?`, now, jobID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO job_events(job_id,from_state,to_state,worker,created_at) VALUES(?,?,'succeeded',?,?)`, jobID, previous, owner, now); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM job_executions WHERE job_id=? AND owner=?`, jobID, owner); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ReleaseJobExecution(ctx context.Context, jobID, owner string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM job_executions WHERE job_id=? AND owner=?`, jobID, owner)
	return err
}
