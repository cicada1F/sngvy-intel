package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct{ DB *sql.DB }

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	s := &Store{DB: db}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err = db.ExecContext(ctx, `PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000;`); err != nil {
		db.Close()
		return nil, err
	}
	if err = s.Migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}
func (s *Store) Close() error { return s.DB.Close() }
func (s *Store) Migrate(ctx context.Context) error {
	const schema = `CREATE TABLE IF NOT EXISTS schema_migrations(version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS repositories(id INTEGER PRIMARY KEY, owner TEXT NOT NULL, name TEXT NOT NULL, branch TEXT NOT NULL, profile TEXT NOT NULL, upstream TEXT NOT NULL DEFAULT '', last_commit TEXT NOT NULL DEFAULT '', last_synced_at TEXT, UNIQUE(owner,name));
 CREATE TABLE IF NOT EXISTS commits(id INTEGER PRIMARY KEY, repository_id INTEGER NOT NULL REFERENCES repositories(id), sha TEXT NOT NULL, message TEXT NOT NULL DEFAULT '', author TEXT NOT NULL DEFAULT '', committed_at TEXT, observed_at TEXT NOT NULL, UNIQUE(repository_id,sha));
 CREATE TABLE IF NOT EXISTS files(id INTEGER PRIMARY KEY, repository_id INTEGER NOT NULL REFERENCES repositories(id), path TEXT NOT NULL, sha TEXT NOT NULL, size INTEGER NOT NULL DEFAULT 0, content TEXT NOT NULL DEFAULT '', commit_sha TEXT NOT NULL, state TEXT NOT NULL DEFAULT 'present', observed_at TEXT NOT NULL, UNIQUE(repository_id,path,commit_sha));
 CREATE TABLE IF NOT EXISTS content_blobs(git_blob_sha TEXT PRIMARY KEY, content TEXT NOT NULL, content_encoding TEXT NOT NULL, content_sha256 TEXT NOT NULL, size INTEGER NOT NULL, created_at TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS file_observations(id INTEGER PRIMARY KEY, repository_id INTEGER NOT NULL REFERENCES repositories(id), path TEXT NOT NULL, commit_sha TEXT NOT NULL, git_blob_sha TEXT NOT NULL DEFAULT '', size INTEGER NOT NULL DEFAULT 0, state TEXT NOT NULL, observed_at TEXT NOT NULL, UNIQUE(repository_id,path,commit_sha));
 CREATE TABLE IF NOT EXISTS commit_ingestions(repository_id INTEGER NOT NULL REFERENCES repositories(id), commit_sha TEXT NOT NULL, completed_at TEXT NOT NULL, file_count INTEGER NOT NULL DEFAULT 0, deletion_count INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(repository_id,commit_sha));
 CREATE TABLE IF NOT EXISTS repository_comparisons(id INTEGER PRIMARY KEY, upstream_repository_id INTEGER NOT NULL REFERENCES repositories(id), upstream_commit_sha TEXT NOT NULL, fork_repository_id INTEGER NOT NULL REFERENCES repositories(id), fork_commit_sha TEXT NOT NULL, path TEXT NOT NULL, status TEXT NOT NULL CHECK(status IN ('identical','modified','fork_only','upstream_only')), upstream_blob_sha TEXT NOT NULL DEFAULT '', fork_blob_sha TEXT NOT NULL DEFAULT '', compared_at TEXT NOT NULL, UNIQUE(upstream_repository_id,upstream_commit_sha,fork_repository_id,fork_commit_sha,path));
 CREATE INDEX IF NOT EXISTS idx_repository_comparisons_fork ON repository_comparisons(fork_repository_id,fork_commit_sha,status);
 CREATE INDEX IF NOT EXISTS idx_file_observations_commit ON file_observations(repository_id,commit_sha,state);
 CREATE INDEX IF NOT EXISTS idx_file_observations_path ON file_observations(repository_id,path,commit_sha);
 CREATE TABLE IF NOT EXISTS indicators(id INTEGER PRIMARY KEY, kind TEXT NOT NULL, value TEXT NOT NULL, direction TEXT NOT NULL DEFAULT 'unknown', confidence REAL NOT NULL DEFAULT 0.5, first_seen TEXT NOT NULL, last_seen TEXT NOT NULL, UNIQUE(kind,value,direction));
 CREATE TABLE IF NOT EXISTS provenance(id INTEGER PRIMARY KEY, indicator_id INTEGER NOT NULL REFERENCES indicators(id), repository_id INTEGER NOT NULL REFERENCES repositories(id), file_path TEXT NOT NULL, commit_sha TEXT NOT NULL, observed_at TEXT NOT NULL, UNIQUE(indicator_id,repository_id,file_path,commit_sha));
 CREATE TABLE IF NOT EXISTS jobs(id TEXT PRIMARY KEY, task_type TEXT NOT NULL, payload TEXT NOT NULL, state TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL, error TEXT NOT NULL DEFAULT '');
 CREATE TABLE IF NOT EXISTS audit_log(id INTEGER PRIMARY KEY, actor TEXT NOT NULL, action TEXT NOT NULL, target TEXT NOT NULL DEFAULT '', details TEXT NOT NULL DEFAULT '', result TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS job_events(id INTEGER PRIMARY KEY, job_id TEXT NOT NULL REFERENCES jobs(id), from_state TEXT NOT NULL DEFAULT '', to_state TEXT NOT NULL, worker TEXT NOT NULL DEFAULT '', attempt INTEGER NOT NULL DEFAULT 0, error_class TEXT NOT NULL DEFAULT '', message TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS outbox(id INTEGER PRIMARY KEY, job_id TEXT NOT NULL REFERENCES jobs(id), idempotency_key TEXT NOT NULL UNIQUE, task_type TEXT NOT NULL, payload TEXT NOT NULL, state TEXT NOT NULL DEFAULT 'pending', attempts INTEGER NOT NULL DEFAULT 0, next_attempt_at TEXT NOT NULL, lease_owner TEXT NOT NULL DEFAULT '', lease_until TEXT, delivered_at TEXT, last_error TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS idempotency_keys(key TEXT PRIMARY KEY, job_id TEXT NOT NULL REFERENCES jobs(id), created_at TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS worker_heartbeats(worker TEXT PRIMARY KEY, process_id TEXT NOT NULL, state TEXT NOT NULL, last_seen_at TEXT NOT NULL, details TEXT NOT NULL DEFAULT '');
 CREATE TABLE IF NOT EXISTS job_executions(job_id TEXT PRIMARY KEY REFERENCES jobs(id), owner TEXT NOT NULL, lease_until TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 1, heartbeat_at TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS analysis_runs(id TEXT PRIMARY KEY, repository_id INTEGER NOT NULL REFERENCES repositories(id), commit_sha TEXT NOT NULL, profile TEXT NOT NULL, analyzer_version TEXT NOT NULL, state TEXT NOT NULL, started_at TEXT NOT NULL, finished_at TEXT, error TEXT NOT NULL DEFAULT '');
 CREATE TABLE IF NOT EXISTS findings(id INTEGER PRIMARY KEY, analysis_run_id TEXT NOT NULL REFERENCES analysis_runs(id), finding_key TEXT NOT NULL, kind TEXT NOT NULL, severity TEXT NOT NULL, confidence REAL NOT NULL, summary TEXT NOT NULL, details TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, UNIQUE(analysis_run_id,finding_key));
 CREATE TABLE IF NOT EXISTS hub_assets(id INTEGER PRIMARY KEY, asset_type TEXT NOT NULL, name TEXT NOT NULL, path TEXT NOT NULL, description TEXT NOT NULL DEFAULT '', current_version TEXT NOT NULL DEFAULT '', state TEXT NOT NULL DEFAULT 'present', updated_at TEXT NOT NULL, UNIQUE(asset_type,name,path));
 CREATE TABLE IF NOT EXISTS hub_asset_versions(id INTEGER PRIMARY KEY, asset_id INTEGER NOT NULL REFERENCES hub_assets(id), upstream_commit TEXT NOT NULL, content_sha256 TEXT NOT NULL, metadata TEXT NOT NULL DEFAULT '', observed_at TEXT NOT NULL, UNIQUE(asset_id,upstream_commit,content_sha256));
 CREATE TABLE IF NOT EXISTS hub_dependencies(asset_version_id INTEGER NOT NULL REFERENCES hub_asset_versions(id), dependency_type TEXT NOT NULL, dependency_name TEXT NOT NULL, PRIMARY KEY(asset_version_id,dependency_type,dependency_name));
 CREATE TABLE IF NOT EXISTS staging_artifacts(id INTEGER PRIMARY KEY, asset_type TEXT NOT NULL, name TEXT NOT NULL, path TEXT NOT NULL, content_sha256 TEXT NOT NULL, validation_state TEXT NOT NULL, validation_report TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS external_events(id INTEGER PRIMARY KEY, source TEXT NOT NULL, source_event_id TEXT NOT NULL, event_time TEXT, observed_at TEXT NOT NULL, severity TEXT NOT NULL DEFAULT '', direction TEXT NOT NULL DEFAULT 'unknown', source_ip TEXT NOT NULL DEFAULT '', destination_ip TEXT NOT NULL DEFAULT '', signature TEXT NOT NULL DEFAULT '', raw_sha256 TEXT NOT NULL, metadata TEXT NOT NULL DEFAULT '', UNIQUE(source,source_event_id));
 CREATE TABLE IF NOT EXISTS source_cursors(source TEXT NOT NULL, stream TEXT NOT NULL, cursor TEXT NOT NULL, updated_at TEXT NOT NULL, PRIMARY KEY(source,stream));
 CREATE TABLE IF NOT EXISTS action_requests(id TEXT PRIMARY KEY, actor_id TEXT NOT NULL, chat_id TEXT NOT NULL, action TEXT NOT NULL, parameters TEXT NOT NULL, state TEXT NOT NULL, expires_at TEXT NOT NULL, created_at TEXT NOT NULL, completed_at TEXT);
 CREATE TABLE IF NOT EXISTS action_approvals(id INTEGER PRIMARY KEY, action_request_id TEXT NOT NULL REFERENCES action_requests(id), approver_id TEXT NOT NULL, decision TEXT NOT NULL, created_at TEXT NOT NULL, UNIQUE(action_request_id,approver_id));
 CREATE TABLE IF NOT EXISTS callback_tokens(token_hash TEXT PRIMARY KEY, user_id TEXT NOT NULL, chat_id TEXT NOT NULL, message_id TEXT NOT NULL, action TEXT NOT NULL, parameters TEXT NOT NULL, expires_at TEXT NOT NULL, consumed_at TEXT);
 CREATE TABLE IF NOT EXISTS backup_runs(id TEXT PRIMARY KEY, path TEXT NOT NULL, sha256 TEXT NOT NULL, size_bytes INTEGER NOT NULL, integrity_result TEXT NOT NULL, created_at TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS idx_indicators_value ON indicators(value); CREATE INDEX IF NOT EXISTS idx_provenance_indicator ON provenance(indicator_id); CREATE INDEX IF NOT EXISTS idx_files_repo_path ON files(repository_id,path); CREATE INDEX IF NOT EXISTS idx_outbox_state_due ON outbox(state,next_attempt_at); CREATE INDEX IF NOT EXISTS idx_job_events_job_time ON job_events(job_id,created_at); CREATE INDEX IF NOT EXISTS idx_external_events_source_time ON external_events(source,observed_at); CREATE INDEX IF NOT EXISTS idx_hub_asset_versions_asset_time ON hub_asset_versions(asset_id,observed_at);`
	_, err := s.DB.ExecContext(ctx, schema)
	if err != nil {
		return fmt.Errorf("migrate schema: %w", err)
	}
	_, err = s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version,applied_at) VALUES(1,?)`, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version,applied_at) VALUES(2,?)`, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	// Forward-only migration: retain the original content column for compatibility,
	// while explicitly marking base64-encoded binary payloads and their raw SHA-256.
	for _, column := range []struct{ name, definition string }{
		{"content_encoding", "TEXT NOT NULL DEFAULT 'utf-8'"},
		{"content_sha256", "TEXT NOT NULL DEFAULT ''"},
	} {
		rows, queryErr := s.DB.QueryContext(ctx, `PRAGMA table_info(files)`)
		if queryErr != nil {
			return queryErr
		}
		found := false
		for rows.Next() {
			var cid, notnull, pk int
			var name, typ string
			var dflt sql.NullString
			if scanErr := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); scanErr != nil {
				rows.Close()
				return scanErr
			}
			if name == column.name {
				found = true
			}
		}
		rowsErr := rows.Err()
		rows.Close()
		if rowsErr != nil {
			return rowsErr
		}
		if !found {
			if _, alterErr := s.DB.ExecContext(ctx, `ALTER TABLE files ADD COLUMN `+column.name+` `+column.definition); alterErr != nil {
				return fmt.Errorf("add files.%s: %w", column.name, alterErr)
			}
		}
	}
	_, err = s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version,applied_at) VALUES(3,?)`, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version,applied_at) VALUES(4,?)`, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version,applied_at) VALUES(5,?)`, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version,applied_at) VALUES(6,?)`, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	// Version 7 records source-specific classification and immutable analyzer
	// observations without conflating geographic/reference data with threats.
	if _, err = s.DB.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS indicator_observations (
 id INTEGER PRIMARY KEY,
 indicator_id INTEGER NOT NULL REFERENCES indicators(id),
 repository_id INTEGER NOT NULL REFERENCES repositories(id),
 file_path TEXT NOT NULL,
 commit_sha TEXT NOT NULL,
 source_semantics TEXT NOT NULL DEFAULT '',
 analyzer_version TEXT NOT NULL DEFAULT '',
 classification TEXT NOT NULL DEFAULT 'unclassified_reference',
 direction TEXT NOT NULL DEFAULT 'unknown',
 confidence REAL NOT NULL DEFAULT 0.5,
 content_sha256 TEXT NOT NULL DEFAULT '',
 observed_at TEXT NOT NULL,
 UNIQUE(indicator_id,repository_id,file_path,commit_sha,source_semantics,analyzer_version)
);
CREATE INDEX IF NOT EXISTS idx_indicator_observations_repo_commit ON indicator_observations(repository_id,commit_sha);
CREATE INDEX IF NOT EXISTS idx_indicator_observations_classification ON indicator_observations(classification,direction);
CREATE TABLE IF NOT EXISTS analysis_run_keys (
 repository_id INTEGER NOT NULL REFERENCES repositories(id),
 commit_sha TEXT NOT NULL,
 profile TEXT NOT NULL,
 analyzer_version TEXT NOT NULL,
 run_id TEXT NOT NULL REFERENCES analysis_runs(id),
 PRIMARY KEY(repository_id,commit_sha,profile,analyzer_version),
 UNIQUE(run_id)
);
INSERT OR IGNORE INTO analysis_run_keys(repository_id,commit_sha,profile,analyzer_version,run_id)
 SELECT repository_id,commit_sha,profile,analyzer_version,id FROM analysis_runs ORDER BY started_at,id;
`); err != nil {
		return fmt.Errorf("migration 7: %w", err)
	}
	_, err = s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version,applied_at) VALUES(7,?)`, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	// Migration 8 keeps geographic network ranges separate from threat IOCs.
	// Each file/commit observation is append-only; current state is projected
	// by selecting the latest observation for each source path and prefix.
	if _, err = s.DB.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS network_ranges (
 id INTEGER PRIMARY KEY,
 family INTEGER NOT NULL CHECK(family IN (4,6)),
 prefix TEXT NOT NULL,
 first_seen TEXT NOT NULL,
 last_seen TEXT NOT NULL,
 UNIQUE(family,prefix)
);
CREATE TABLE IF NOT EXISTS network_range_observations (
 id INTEGER PRIMARY KEY,
 range_id INTEGER NOT NULL REFERENCES network_ranges(id),
 repository_id INTEGER NOT NULL REFERENCES repositories(id),
 file_path TEXT NOT NULL,
 commit_sha TEXT NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('present','absent')),
 source_semantics TEXT NOT NULL,
 content_sha256 TEXT NOT NULL DEFAULT '',
 observed_at TEXT NOT NULL,
 UNIQUE(range_id,repository_id,file_path,commit_sha)
);
CREATE INDEX IF NOT EXISTS idx_network_range_obs_source ON network_range_observations(repository_id,file_path,observed_at);
CREATE INDEX IF NOT EXISTS idx_network_range_obs_range ON network_range_observations(range_id,observed_at);
`); err != nil {
		return fmt.Errorf("migration 8: %w", err)
	}
	_, err = s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version,applied_at) VALUES(8,?)`, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	// Version 9 stores evidence-based capability deltas for the distinct
	// dotX12 upstream and sngvy fork of traffic-guard.
	if _, err = s.DB.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS traffic_guard_semantic_deltas (
 id INTEGER PRIMARY KEY,
 upstream_repository_id INTEGER NOT NULL REFERENCES repositories(id),
 upstream_commit_sha TEXT NOT NULL,
 fork_repository_id INTEGER NOT NULL REFERENCES repositories(id),
 fork_commit_sha TEXT NOT NULL,
 path TEXT NOT NULL,
 feature TEXT NOT NULL,
 delta TEXT NOT NULL CHECK(delta IN ('shared','added_in_fork','missing_in_fork')),
 upstream_evidence TEXT NOT NULL DEFAULT '',
 fork_evidence TEXT NOT NULL DEFAULT '',
 upstream_content_sha256 TEXT NOT NULL DEFAULT '',
 fork_content_sha256 TEXT NOT NULL DEFAULT '',
 analyzer_version TEXT NOT NULL,
 observed_at TEXT NOT NULL,
 UNIQUE(upstream_repository_id,upstream_commit_sha,fork_repository_id,fork_commit_sha,path,feature,analyzer_version)
);
CREATE INDEX IF NOT EXISTS idx_tg_semantic_pair ON traffic_guard_semantic_deltas(upstream_repository_id,upstream_commit_sha,fork_repository_id,fork_commit_sha);
CREATE INDEX IF NOT EXISTS idx_tg_semantic_feature ON traffic_guard_semantic_deltas(feature,delta);
`); err != nil {
		return fmt.Errorf("migration 9: %w", err)
	}
	_, err = s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version,applied_at) VALUES(9,?)`, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	if err := s.migrateTrafficGuardAST(ctx); err != nil {
		return fmt.Errorf("migration 10: %w", err)
	}
	return nil
}
func (s *Store) Audit(ctx context.Context, actor, action, target, details, result string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO audit_log(actor,action,target,details,result,created_at) VALUES(?,?,?,?,?,?)`, actor, action, target, details, result, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

func (s *Store) CreateJob(ctx context.Context, id, taskType, payload, state string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.DB.ExecContext(ctx, `INSERT INTO jobs(id,task_type,payload,state,created_at,updated_at) VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`, id, taskType, payload, state, now, now)
	return err
}
func (s *Store) SetJobState(ctx context.Context, id, state, message string) error {
	if id == "" {
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var previous string
	if err = tx.QueryRowContext(ctx, `SELECT state FROM jobs WHERE id=?`, id).Scan(&previous); err != nil {
		return err
	}
	if previous == state {
		return tx.Commit()
	}
	if _, err = tx.ExecContext(ctx, `UPDATE jobs SET state=?,error=?,updated_at=? WHERE id=?`, state, message, now, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO job_events(job_id,from_state,to_state,message,created_at) VALUES(?,?,?,?,?)`, id, previous, state, message, now); err != nil {
		return err
	}
	return tx.Commit()
}
