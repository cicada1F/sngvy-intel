package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestAcceptJobPersistsJobEventAndOutboxAtomically(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.AcceptJob(ctx, "job-1", "github:sync", `{"repo":"demo"}`, "key-1", "test", "sngvy/demo"); err != nil {
		t.Fatal(err)
	}
	var state, outboxState string
	if err := s.DB.QueryRow(`SELECT state FROM jobs WHERE id='job-1'`).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRow(`SELECT state FROM outbox WHERE job_id='job-1'`).Scan(&outboxState); err != nil {
		t.Fatal(err)
	}
	if state != "accepted" || outboxState != "pending" {
		t.Fatalf("unexpected states: job=%s outbox=%s", state, outboxState)
	}
	var events int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM job_events WHERE job_id='job-1'`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 1 {
		t.Fatalf("expected one initial event, got %d", events)
	}
}

func TestAcceptJobRejectsDuplicateIdempotencyKey(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.AcceptJob(ctx, "job-1", "github:sync", `{}`, "same-key", "test", "one"); err != nil {
		t.Fatal(err)
	}
	if err := s.AcceptJob(ctx, "job-2", "github:sync", `{}`, "same-key", "test", "two"); err == nil {
		t.Fatal("expected duplicate idempotency key error")
	}
	var count int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM jobs`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("duplicate acceptance leaked a job row: %d", count)
	}
}

func TestLeaseOutboxReclaimsExpiredLease(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.AcceptJob(ctx, "job-1", "github:sync", `{}`, "key-1", "test", "one"); err != nil {
		t.Fatal(err)
	}
	id, jobID, _, _, err := s.LeaseOutbox(ctx, "dispatcher-a", time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if jobID != "job-1" {
		t.Fatalf("unexpected job ID %q", jobID)
	}
	time.Sleep(5 * time.Millisecond)
	id2, jobID2, _, _, err := s.LeaseOutbox(ctx, "dispatcher-b", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if id2 != id || jobID2 != jobID {
		t.Fatalf("lease was not reclaimed: (%d,%s) != (%d,%s)", id2, jobID2, id, jobID)
	}
	if err := s.MarkOutboxDelivered(ctx, id, "dispatcher-a"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("old lease owner should not acknowledge: %v", err)
	}
	if err := s.DeliverOutbox(ctx, id2, "dispatcher-b", jobID2); err != nil {
		t.Fatal(err)
	}
	var jobState, outboxState string
	_ = s.DB.QueryRow(`SELECT state FROM jobs WHERE id=?`, jobID).Scan(&jobState)
	_ = s.DB.QueryRow(`SELECT state FROM outbox WHERE id=?`, id).Scan(&outboxState)
	if jobState != "queued" || outboxState != "delivered" {
		t.Fatalf("unexpected delivery states: job=%s outbox=%s", jobState, outboxState)
	}
}

func TestNewJobID(t *testing.T) {
	a, err := NewJobID()
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewJobID()
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 32 || a == b {
		t.Fatalf("invalid or repeated IDs: %q %q", a, b)
	}
}

func TestFailOutboxRetriesThenDeadLettersAtomically(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.AcceptJob(ctx, "job-fail", "github:sync", `{}`, "key-fail", "test", "one"); err != nil {
		t.Fatal(err)
	}
	id, _, _, _, err := s.LeaseOutbox(ctx, "dispatcher", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	dead, err := s.FailOutbox(ctx, id, "dispatcher", "redis unavailable", time.Now().Add(time.Second), 2)
	if err != nil || dead {
		t.Fatalf("first failure: dead=%v err=%v", dead, err)
	}
	id, _, _, _, err = s.LeaseOutbox(ctx, "dispatcher", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	dead, err = s.FailOutbox(ctx, id, "dispatcher", "redis unavailable", time.Now(), 2)
	if err != nil || !dead {
		t.Fatalf("second failure: dead=%v err=%v", dead, err)
	}
	var outboxState, jobState string
	if err = s.DB.QueryRow(`SELECT state FROM outbox WHERE id=?`, id).Scan(&outboxState); err != nil {
		t.Fatal(err)
	}
	if err = s.DB.QueryRow(`SELECT state FROM jobs WHERE id='job-fail'`).Scan(&jobState); err != nil {
		t.Fatal(err)
	}
	if outboxState != "dead_letter" || jobState != "dead_letter" {
		t.Fatalf("states outbox=%s job=%s", outboxState, jobState)
	}
	var events int
	if err = s.DB.QueryRow(`SELECT COUNT(*) FROM job_events WHERE job_id='job-fail' AND to_state='dead_letter'`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 1 {
		t.Fatalf("expected one terminal event, got %d", events)
	}
}

func TestFailJobAttemptMarksFinalAttemptDeadLetter(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.AcceptJob(ctx, "job-worker", "github:sync", `{}`, "key-worker", "test", "one"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetJobState(ctx, "job-worker", "queued", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SetJobState(ctx, "job-worker", "running", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.FailJobAttempt(ctx, "job-worker", "permanent failure", 8, 8); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := s.DB.QueryRow(`SELECT state FROM jobs WHERE id='job-worker'`).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "dead_letter" {
		t.Fatalf("expected dead_letter, got %s", state)
	}
}

func TestAcceptJobIdempotentReturnsOriginalJob(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	first, err := s.AcceptJobIdempotent(ctx, "job-a", "analysis:run", `{"repo":"demo"}`, "analysis-key", "worker", "sngvy/demo")
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.AcceptJobIdempotent(ctx, "job-b", "analysis:run", `{"repo":"demo"}`, "analysis-key", "worker", "sngvy/demo")
	if err != nil {
		t.Fatal(err)
	}
	if first != "job-a" || second != first {
		t.Fatalf("expected original job ID job-a, got first=%q second=%q", first, second)
	}
	var count int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM jobs`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("idempotent acceptance created %d jobs", count)
	}
}

func TestAcceptJobIdempotentRejectsKeyReuseWithDifferentPayload(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.AcceptJobIdempotent(ctx, "job-a", "analysis:run", `{"repo":"one"}`, "stable-key", "worker", "one"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AcceptJobIdempotent(ctx, "job-b", "analysis:run", `{"repo":"two"}`, "stable-key", "worker", "two"); err == nil {
		t.Fatal("expected mismatched idempotency-key reuse to fail")
	}
}
