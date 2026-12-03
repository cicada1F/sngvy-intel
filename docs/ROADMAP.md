# Implementation status and roadmap

This archive is an early development prototype. Do not treat every route or feature in the design specifications as implemented. The detailed contracts in `docs/specs/` define the target system; this status file records known gaps.

## Present in 0.1.0-dev source

- Go binary with API, worker, dispatcher, scheduler and Telegram process modes.
- SQLite schema for repositories, commits, file snapshots, indicators, provenance, jobs, job events, idempotency keys, outbox and audit.
- Redis/Asynq client and GitHub sync task. API, CLI sync-all and Telegram sync now accept jobs through SQLite transactional outbox; dispatcher leases and publishes with the same durable job ID; expired leases can be reclaimed.
- Configured list of 13 repositories, including separate dotX12 upstream and sngvy fork entries.
- GitHub metadata, commit and recursive tree retrieval; transactional latest-commit snapshots with immutable file observations, deletion tombstones and SHA-based incremental downloads. The Asynq worker now uses the shared `githubsync` engine and the authoritative `config/repositories/manifest.yaml` include/exclude policies.
- Initial IOC extraction for IPv4/CIDR/domain/hash types.
- Minimal Telegram command handlers and staging file writer.

## Known gaps — not yet complete

- Outbox has retry scheduling and atomic terminal dead-lettering after 12 dispatcher delivery attempts. Worker failures are recorded as retry_wait and the final Asynq attempt is recorded as dead_letter. Dispatcher crash windows, multi-process contention, Redis failure recovery and duplicate delivery semantics still require full integration/fault-injection tests. API readiness checks SQLite only; queue delivery health must be monitored separately.
- Only the GitHub sync worker handler is implemented. Separate stage-specific worker binaries/services and handlers for analysis, CrowdSec, integrations, maintenance and notifications are not complete.
- No complete Asynq inspector/DLQ management, retry lineage, stuck-task recovery or scheduler leader election. Durable dead-letter state is recorded, but operator inspection/replay tooling is not implemented.
- GitHub commit pagination/catch-up is still incomplete: the current sync snapshots the latest commit, not every missed intermediate commit. Large blobs above 512 KiB are intentionally skipped; binary-safe blob storage, Git tree fallback and content-addressed storage remain incomplete. Manifest policies are loaded and applied, but semantic policy fields (such as repository `semantics` and `outputs`) are not yet consumed by analyzers.
- Deletion tracking and analysis are rudimentary; no complete analyzer profiles or upstream/fork semantic diff.
- IOC validation, IPv6 normalization, URL extraction, confidence policy, direction inference and source-specific provenance semantics need completion.
- CrowdSec Hub full-catalogue sync/dependency validation and per-node installed asset inventory are not complete.
- CrowdSec LAPI read/control, exact decision preview and multi-admin approvals are not complete in source.
- Telegram inline navigation, production-grade RBAC, callback token store/replay defense, notifications and broad operational controls are not complete.
- Maltrail/RemnaAdmin connectors, Prometheus metrics, robust backup/restore and acceptance/fault-injection suites are not complete.
- Compose has no separate stage-specific workers, Prometheus or exporter in this archive.

## Required before any production use

Complete all specs; add migrations forward-only; implement durable outbox and idempotency; split workers; finish collector and analyzers; implement source adapters; finish Telegram security; add integration/fault tests; validate resource budgets; run backup/restore; conduct a security review. Keep production CrowdSec/firewall/DNS/Remnawave changes out of scope unless separately authorized.

## Iteration 0.1.0-dev — durable worker execution

Implemented in the current development tree:
- SQLite `job_executions` records persist the active worker owner, lease expiry, attempt count and heartbeat timestamp.
- `ClaimJobExecution` atomically suppresses duplicate deliveries while a lease is live and allows recovery after lease expiry.
- Worker heartbeats renew leases during long GitHub synchronization tasks.
- Completion and failure writes are owner-checked; an expired worker cannot complete or overwrite a job after another worker has reclaimed it.
- Terminal jobs are not claimable again; execution history remains in `job_events` and attempt metadata.

Still requires environment-backed verification:
- SQLite concurrency tests across multiple OS processes, not just multiple goroutines.
- Asynq integration tests for duplicate TaskID delivery, worker crash/retry timing, and task timeout behavior.
- A dedicated recovery monitor for jobs whose Asynq task has exhausted retries while a durable execution lease remains.
- Full versioned migration runner and migration tests for existing databases.

## Iteration 0.1.0-dev — GitHub snapshot ingestion foundation

Added `internal/githubsync` as a transactional snapshot-ingestion engine:
- Resolves `branch: auto` from the repository default branch.
- Reads the selected commit's recursive Git tree and refuses truncated trees rather than silently persisting incomplete snapshots.
- Applies include/exclude manifest patterns (including recursive `**/` and directory exclusions).
- Fetches only files whose Git blob SHA differs from the latest stored observation.
- Decodes GitHub Contents API base64 payloads and stores immutable per-commit file observations.
- Records deletion tombstones and updates the repository's last successfully synchronized commit only in the same SQLite transaction.
- Adds an audit event with snapshot counts.

The engine is now wired into the Asynq worker. The executable loads the authoritative repository manifest from `config/repositories/manifest.yaml` (override with `SNGVY_REPOSITORY_MANIFEST`), and the worker passes each repository’s include/exclude patterns and upstream metadata to the shared engine. Files larger than 512 KiB are skipped deliberately to avoid Contents API size failures. Paginated historical catch-up, tree/blob fallback, binary-safe content storage and upstream/fork semantic diffing remain open work. SQL integration still needs tests against modernc SQLite once dependencies can be resolved.
