# DATABASE_SPEC — SQLite source of truth

Status: target contract. Existing v1 schema is an initial subset and requires forward-only migrations.

## Rules

SQLite is the durable source of truth. WAL mode, foreign keys, busy timeout, one writer transaction at a time, bounded connection pool. Backups use SQLite online backup or `VACUUM INTO`; never copy a live WAL database with a plain file copy. Store UTC RFC3339Nano timestamps. IDs are stable UUID/ULID strings where externally exposed. Do not mutate historical facts; append observations and project current state separately.

## Required logical tables

- `schema_migrations` — ordered migration version/checksum/applied timestamp.
- `repositories`, `repository_profiles`, `repository_relations` — 13 roots, manifest version, branch, profile, upstream/fork links.
- `commits`, `commit_parents`, `file_snapshots`, `file_observations` — immutable commit/file history, SHA-256, Git blob SHA, size, state, commit and observed time. Large content stored by content hash.
- `analysis_runs`, `findings`, `finding_events` — analyzer version/profile, deterministic finding key, classification history.
- `indicators`, `indicator_observations`, `provenance`, `indicator_relationships` — normalized typed value, direction, confidence, first/last observed, source and commit provenance. Deduplication must not discard source rows.
- `network_ranges` — geography/reference ranges kept separate from malicious indicators.
- `jobs`, `job_events`, `outbox`, `idempotency_keys`, `worker_leases` — durable queue control plane.
- `hub_assets`, `hub_asset_versions`, `hub_dependencies`, `hub_sync_runs`, `staging_artifacts` — full catalogue history and local output checksums.
- `external_events`, `source_cursors` — Maltrail/RemnaAdmin read-only integration cursors and deduplicated observations.
- `telegram_users`, `telegram_roles`, `telegram_sessions`, `action_requests`, `action_approvals`, `callback_tokens` — access and approval records; store token hashes, not plaintext.
- `audit_log` — append-only actor/action/target/parameters/result/correlation.
- `backup_runs`, `notification_outbox`, `notification_deliveries`, `worker_heartbeats`.

## Invariants and indexes

Foreign keys enabled. Unique constraints on repository owner/name, repository+commit SHA, repository+path+commit, source event identity, indicator canonical key, provenance tuple, task idempotency key and callback token hash. Index time-series queries by observed_at; indicators by kind/value/direction; jobs by state/updated_at; outbox by state/next_attempt_at; files by repo/path/commit. Never use `INSERT OR REPLACE` for historical records because it deletes/recreates rows. Use append-only inserts and explicit current-state projections.

## Retention

No automatic deletion of commits, indicator provenance, job/audit events or action approvals in the initial release. Cache and raw external event retention may be bounded only by explicit policy, with summary/hash retained. Backups have independent retention and verification. Retention must never delete source evidence needed by an indicator.


### 0.1.2-dev file payload encoding

`files.content` stores UTF-8 text directly when the raw payload is valid UTF-8. Otherwise it stores standard base64. `files.content_encoding` is `utf-8` or `base64`; `files.content_sha256` is the lowercase SHA-256 of the decoded original bytes. Migration 3 adds both columns with backward-compatible defaults. Consumers must decode according to `content_encoding` before parsing or hashing content.


### 0.1.2-dev historical GitHub observations

- `content_blobs` stores one immutable payload per Git blob SHA, with explicit content encoding, raw-content SHA-256 and byte size.
- `file_observations` records the state of a selected path at a specific commit (`present` or `deleted`) and references the Git blob SHA when present.
- `commit_ingestions` is the durable completion marker for each repository/commit pair, including commits with zero selected paths.
- These records are append-only. A later commit adds observations; it does not overwrite prior commit facts.
- `files` remains as the latest-head compatibility snapshot while consumers migrate to `file_observations` and `content_blobs`.


### 0.1.3-dev repository comparisons

`repository_comparisons` stores append-only path classifications pinned to one upstream commit and one fork commit. Status is one of `identical`, `modified`, `fork_only`, or `upstream_only`; both Git blob SHAs and both repository IDs are retained. The unique key includes both commit identities and the path, making retries idempotent without overwriting prior comparisons. These rows describe source divergence only and must not be interpreted as maliciousness, IOC confidence, or deployment eligibility.


### 0.1.4-dev analyzer provenance

Migration 7 adds `indicator_observations`, an append-only per-file/per-commit record containing source semantics, analyzer/policy version, source classification, direction, confidence, content SHA-256 and observed time. `analysis_run_keys` provides a unique identity without deleting legacy run records. `analysis_runs` is uniquely identified by repository, commit, profile and analyzer version. Aggregate `indicators` are deduplicated by kind/value/direction, while observations preserve every distinct source path and commit. Source classification is not a maliciousness verdict.


### 0.1.5-dev network range history

Migration 8 adds `network_ranges` and append-only `network_range_observations`. IPv4 and IPv6 CIDR prefixes are canonicalized and stored as geographic/reference data, never as malicious indicators. Each observation is scoped to repository, source path and commit, with `present`/`absent` state, source semantics, content SHA-256 and observed time. The current projection is the latest observation per range and source path; a range remains current while at least one source path still reports it present. Bare host IPs are excluded from the subnet artifact.


Migration 9 adds `traffic_guard_semantic_deltas`, an append-only evidence table for the pinned `dotX12/traffic-guard` upstream and `sngvy/traffic-guard` fork comparison. Rows are keyed by both repository/commit identities, path, feature and analyzer version; they retain evidence patterns and SHA-256 values for both source blobs. `delta` is one of `shared`, `added_in_fork`, or `missing_in_fork`. These are lexical source/config capability signals, not vulnerability or runtime verdicts.
