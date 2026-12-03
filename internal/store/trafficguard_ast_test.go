package store

import (
	"context"
	"testing"
)

func TestMigration10IsIdempotent(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, table := range []string{"traffic_guard_ast_files", "traffic_guard_ast_facts", "traffic_guard_ast_deltas"} {
		var name string
		if err := s.DB.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name); err != nil {
			t.Fatalf("migration did not create %s: %v", table, err)
		}
	}
	var version int
	if err := s.DB.QueryRow(`SELECT version FROM schema_migrations WHERE version=10`).Scan(&version); err != nil || version != 10 {
		t.Fatalf("migration 10 not recorded: version=%d err=%v", version, err)
	}
	if err := s.migrateTrafficGuardAST(context.Background()); err != nil {
		t.Fatalf("second migration run failed: %v", err)
	}
}
