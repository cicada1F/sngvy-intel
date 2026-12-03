package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestClaimJobExecutionSuppressesDuplicateAndReclaimsExpiredLease(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "execution.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if err = s.AcceptJob(ctx, "job-exec", "github:sync", `{}`, "key-exec", "test", "repo"); err != nil {
		t.Fatal(err)
	}
	claimed, err := s.ClaimJobExecution(ctx, "job-exec", "worker-a", 20*time.Millisecond)
	if err != nil || !claimed {
		t.Fatalf("first claim: claimed=%v err=%v", claimed, err)
	}
	claimed, err = s.ClaimJobExecution(ctx, "job-exec", "worker-b", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if claimed {
		t.Fatal("duplicate worker acquired a live execution lease")
	}
	time.Sleep(30 * time.Millisecond)
	claimed, err = s.ClaimJobExecution(ctx, "job-exec", "worker-b", time.Minute)
	if err != nil || !claimed {
		t.Fatalf("expired lease was not reclaimed: claimed=%v err=%v", claimed, err)
	}
	if err = s.CompleteJobExecution(ctx, "job-exec", "worker-a"); !errors.Is(err, ErrExecutionLeaseLost) {
		t.Fatalf("old owner must not complete reclaimed job: %v", err)
	}
	if err = s.CompleteJobExecution(ctx, "job-exec", "worker-b"); err != nil {
		t.Fatal(err)
	}
	claimed, err = s.ClaimJobExecution(ctx, "job-exec", "worker-c", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if claimed {
		t.Fatal("terminal job was claimed again")
	}
	var state string
	if err = s.DB.QueryRow(`SELECT state FROM jobs WHERE id='job-exec'`).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "succeeded" {
		t.Fatalf("expected succeeded, got %s", state)
	}
}

func TestRenewJobExecutionRequiresCurrentOwner(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "renew.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if err = s.AcceptJob(ctx, "job-renew", "github:sync", `{}`, "key-renew", "test", "repo"); err != nil {
		t.Fatal(err)
	}
	if ok, e := s.ClaimJobExecution(ctx, "job-renew", "worker-a", time.Minute); e != nil || !ok {
		t.Fatalf("claim: %v %v", ok, e)
	}
	if err = s.RenewJobExecution(ctx, "job-renew", "worker-b", time.Minute); !errors.Is(err, ErrExecutionLeaseLost) {
		t.Fatalf("wrong owner renewed lease: %v", err)
	}
	if err = s.RenewJobExecution(ctx, "job-renew", "worker-a", time.Minute); err != nil {
		t.Fatal(err)
	}
}
