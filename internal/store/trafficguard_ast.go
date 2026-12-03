package store

import (
	"context"
	"fmt"
	"time"
)

// migrateTrafficGuardAST adds append-only storage for AST observations and
// upstream/fork deltas. It is forward-only and safe to run on every startup.
func (s *Store) migrateTrafficGuardAST(ctx context.Context) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	const schema = `
CREATE TABLE IF NOT EXISTS traffic_guard_ast_files (
 id INTEGER PRIMARY KEY,
 upstream_repository_id INTEGER NOT NULL REFERENCES repositories(id),
 upstream_commit_sha TEXT NOT NULL,
 fork_repository_id INTEGER NOT NULL REFERENCES repositories(id),
 fork_commit_sha TEXT NOT NULL,
 path TEXT NOT NULL,
 side TEXT NOT NULL CHECK(side IN ('upstream','fork')),
 git_blob_sha TEXT NOT NULL,
 content_sha256 TEXT NOT NULL,
 package_name TEXT NOT NULL DEFAULT '',
 imports_json TEXT NOT NULL DEFAULT '[]',
 diagnostics_json TEXT NOT NULL DEFAULT '[]',
 parse_complete INTEGER NOT NULL CHECK(parse_complete IN (0,1)),
 analyzer_version TEXT NOT NULL,
 observed_at TEXT NOT NULL,
 UNIQUE(upstream_repository_id,upstream_commit_sha,fork_repository_id,fork_commit_sha,path,side,analyzer_version)
);
CREATE INDEX IF NOT EXISTS idx_tg_ast_files_pair ON traffic_guard_ast_files(upstream_repository_id,upstream_commit_sha,fork_repository_id,fork_commit_sha,path);
CREATE TABLE IF NOT EXISTS traffic_guard_ast_facts (
 id INTEGER PRIMARY KEY,
 file_id INTEGER NOT NULL REFERENCES traffic_guard_ast_files(id),
 fact_kind TEXT NOT NULL CHECK(fact_kind IN ('symbol','call','call_edge')),
 identity TEXT NOT NULL,
 details_json TEXT NOT NULL,
 UNIQUE(file_id,fact_kind,identity)
);
CREATE INDEX IF NOT EXISTS idx_tg_ast_facts_kind_identity ON traffic_guard_ast_facts(fact_kind,identity);
CREATE TABLE IF NOT EXISTS traffic_guard_ast_deltas (
 id INTEGER PRIMARY KEY,
 upstream_repository_id INTEGER NOT NULL REFERENCES repositories(id),
 upstream_commit_sha TEXT NOT NULL,
 fork_repository_id INTEGER NOT NULL REFERENCES repositories(id),
 fork_commit_sha TEXT NOT NULL,
 path TEXT NOT NULL,
 fact_kind TEXT NOT NULL CHECK(fact_kind IN ('symbol','call','call_edge')),
 identity TEXT NOT NULL,
 delta TEXT NOT NULL CHECK(delta IN ('shared','added_in_fork','missing_in_fork')),
 upstream_present INTEGER NOT NULL CHECK(upstream_present IN (0,1)),
 fork_present INTEGER NOT NULL CHECK(fork_present IN (0,1)),
 upstream_parse_complete INTEGER NOT NULL CHECK(upstream_parse_complete IN (0,1)),
 fork_parse_complete INTEGER NOT NULL CHECK(fork_parse_complete IN (0,1)),
 upstream_details_json TEXT NOT NULL DEFAULT '',
 fork_details_json TEXT NOT NULL DEFAULT '',
 analyzer_version TEXT NOT NULL,
 observed_at TEXT NOT NULL,
 UNIQUE(upstream_repository_id,upstream_commit_sha,fork_repository_id,fork_commit_sha,path,fact_kind,identity,analyzer_version)
);
CREATE INDEX IF NOT EXISTS idx_tg_ast_deltas_pair ON traffic_guard_ast_deltas(upstream_repository_id,upstream_commit_sha,fork_repository_id,fork_commit_sha,path);
CREATE INDEX IF NOT EXISTS idx_tg_ast_deltas_kind ON traffic_guard_ast_deltas(fact_kind,delta);
`
	if _, err := tx.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("create TrafficGuard AST tables: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO schema_migrations(version,applied_at) VALUES(10,?)`,
		time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return fmt.Errorf("record migration 10: %w", err)
	}
	return tx.Commit()
}
