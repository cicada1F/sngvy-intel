# Implementation status and roadmap

This archive is a partially verified 0.1.9 development release. It is not production-ready. Do not treat every route or feature in the design specifications as implemented. The detailed contracts in `docs/specs/` define the target system; this status file records known gaps.

## Present in 0.1.9 source

- Go binary with API, GitHub worker, analysis-worker, dispatcher, scheduler and Telegram process modes.
- SQLite schema for repositories, commits, file snapshots, indicators, provenance, jobs, job events, idempotency keys, outbox and audit.
- Redis/Asynq client and GitHub sync task. API, CLI sync-all and Telegram sync now accept jobs through SQLite transactional outbox; dispatcher leases and publishes with the same durable job ID; expired leases can be reclaimed.
- Configured list of 13 repositories, including separate dotX12 upstream and sngvy fork entries.
- GitHub metadata, commit and tree retrieval; recursive tree truncation triggers a bounded non-recursive subtree walk. Transactional latest-commit snapshots plus per-commit immutable file observations and deletion tombstones. Git blobs are stored content-addressably by Git blob SHA and reused across commits. Current-head and historical downloads are verified against Git object SHA-1; historical cache reads also verify size and SHA-256. Current-head network downloads happen before the SQLite write transaction. The Asynq worker uses the shared `githubsync` engine and authoritative strict-decoded manifest include/exclude policies.
- Commit-pinned path-level upstream/fork comparison is implemented for configured relations. `repository_comparisons` stores `identical`, `modified`, `fork_only` and `upstream_only` paths separately for each upstream/fork commit pair. This is source divergence metadata, not IOC classification.
- Initial typed IOC extraction for IPv4/IPv6/CIDR/domain/URL/hash types.
- Manifest source semantics and output types are now loaded rather than discarded.
- Dedicated analysis queue and `analysis-worker` process consume durable analysis jobs handed off by the GitHub sync worker. Stage handoff is persisted through SQLite outbox and an idempotency key tied to repository head, profile, analyzer version and source-policy digest. Analysis runs, indicators, immutable source-specific observations and provenance remain transactional. Spamhaus direction is kept outbound; AntiScanner remains candidate-only; Russian subnet ranges remain geographic references; BitTorrent/DHT references are not treated as malicious.
- Minimal Telegram command handlers and staging file writer.
- TrafficGuard Go AST analysis is integrated into the analysis worker. Version 0.1.9 verifies pinned Git blob bytes, retains partial-parse diagnostics without asserting deltas from incomplete ASTs, and uses conservative executable-token recognition.

## Known gaps — not yet complete in 0.1.9

- Outbox has retry scheduling and atomic terminal dead-lettering after 12 dispatcher delivery attempts. Worker failures are recorded as retry_wait and the final Asynq attempt is recorded as dead_letter. Dispatcher crash windows, multi-process contention, Redis failure recovery and duplicate delivery semantics still require full integration/fault-injection tests. API readiness checks SQLite only; queue delivery health must be monitored separately.
- GitHub sync and analysis have separate Asynq queues and Compose worker services. Separate workers/handlers for CrowdSec, integrations, maintenance and notifications are not complete.
- No complete Asynq inspector/DLQ management, retry lineage, stuck-task recovery or scheduler leader election. Durable dead-letter state is recorded, but operator inspection/replay tooling is not implemented.
- GitHub ingestion paginates commit metadata and materializes selected file observations for each newly discovered commit, oldest-first, including deletion tombstones. Unique Git blobs are stored once in `content_blobs`; per-commit path state is stored in `file_observations`, with `commit_ingestions` markers making restart/backfill idempotent. A one-time backfill is triggered for databases upgraded from 0.1.1-dev. Large blobs use the Git Blob API up to its 100 MiB object ceiling; non-UTF-8 bytes are stored losslessly as base64 with explicit encoding and raw-content SHA-256. Recursive tree truncation uses non-recursive subtree fallback with bounded depth/entry count; non-recursive API truncation still fails closed. Manifest semantic fields (`semantics` and `outputs`) are loaded and used by the initial analysis pipeline; the RussianSubnetsHandbook output declarations now gate IPv4/IPv6 staging generation.
- Analysis is an initial generic text extractor, not a complete set of repository-specific analyzers. It now runs as a separate durable queue stage; deterministic profile-specific findings and most domain-specific parsers remain open. Binary payloads are skipped unless their bytes are valid UTF-8. RussianSubnetsHandbook now has a dedicated CIDR path, but it does not yet parse every upstream data format or infer geography/country metadata.
- IOC extraction and source semantics are now persisted with per-file/per-commit provenance, but validation/reputation enrichment, relationships, freshness decay, line-level evidence and stronger URL/domain canonicalization remain open. Confidence values are conservative source-role defaults, not measured threat probabilities.
- Upstream/fork comparison includes path-level content equality/divergence and a Go AST structural layer for TrafficGuard. Type-resolved semantics, control/data-flow, merge-base-aware patch attribution and line-level diffs remain open.
- CrowdSec Hub full-catalogue sync/dependency validation and per-node installed asset inventory are not complete.
- CrowdSec LAPI read/control, exact decision preview and multi-admin approvals are not complete in source.
- Telegram navigation is minimal; production-grade role-based permissions, durable update deduplication, notifications and broad operational controls are not complete. One-use callback tokens are stored in Redis with a short TTL and consumed via GETDEL, but that is not a full RBAC system.
- Maltrail/RemnaAdmin connectors, Prometheus metrics, robust backup/restore and acceptance/fault-injection suites are not complete.
- Compose now has separate GitHub sync and analysis workers; CrowdSec/integration/maintenance/notification workers, Prometheus and exporter remain unimplemented.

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
- Decodes GitHub Contents API base64 payloads and stores immutable current-head file observations.
- Records deletion tombstones and updates the repository's last successfully synchronized commit only in the same SQLite transaction.
- Adds an audit event with snapshot counts.

At 0.1.0-dev, large files were skipped and historical commit pagination was not present. Iteration 0.1.1-dev below adds commit metadata catch-up and binary-safe Git Blob retrieval. Per-commit file diffs, recursive-tree fallback and upstream/fork semantic diffing remain open. SQL integration still needs tests against modernc SQLite once dependencies can be resolved.


## Iteration 0.1.2-dev — Historical file observations and content-addressed blobs

Implemented:
- Every newly ingested commit is materialized oldest-first into immutable `file_observations` rows, including `present` records and deletion tombstones.
- `content_blobs` stores unique Git blobs by Git blob SHA; a blob shared across multiple commits is fetched once and referenced by multiple observations.
- `commit_ingestions` records completion even when a commit has no selected paths, making retries and restarts idempotent.
- Upgrading from 0.1.1-dev triggers a one-time historical backfill because that version retained commit metadata but only materialized the latest head.
- Tree truncation fails closed before committing the snapshot/history transaction.

Known limitations: historical tree retrieval still requires one Git Trees API request per commit; truncated trees do not yet use subtree fallback. The full history and blob downloads can be API-intensive on first backfill.

## Iteration 0.1.1-dev — GitHub history metadata and binary-safe current snapshots

Implemented:
- GitHub commit listing now supports `page` and `per_page`; the syncer walks pages until it reaches the last successfully synchronized head or the end of reachable history.
- Initial sync persists commit metadata for the reachable history. Later syncs fetch only commits newer than the stored head. A 1,000-page ceiling fails closed instead of silently claiming complete history.
- Current-head files larger than 512 KiB are retrieved through the Git Blob API rather than skipped; responses are bounded to 140 MiB to accommodate the base64 JSON envelope for GitHub's 100 MiB blob limit.
- File observations carry `content_encoding` and SHA-256 of original bytes. Invalid UTF-8 content is stored as base64, preserving the original byte sequence.
- SQLite migration 3 adds the content metadata columns to existing databases without rewriting or deleting historical rows.
- Tests cover GitHub pagination parameters, Git Blob response decoding, base64 line wrapping, binary round-trip preservation and UTF-8 readability.

Explicit limitations:
- Only commit metadata is caught up historically. File trees/content are materialized for the current head only; per-commit additions/modifications/deletions and historical file provenance still need a separate diff ingestion stage.
- Truncated recursive trees still stop the sync; subtree fallback is not yet implemented.
- GitHub's Git Blob API does not provide an unlimited object size; blobs beyond its 100 MiB limit fail the repository sync rather than being silently dropped.
- The full dependency-backed test suite and live GitHub/SQLite integration were not executable in the authoring environment because the Go module proxy was unreachable.


## Iteration 0.1.3-dev — tree recovery and upstream/fork comparison

Implemented:
- If GitHub's recursive Git Trees response is truncated, the client discards that partial result and traverses non-recursive tree objects, preserving path prefixes. Shared tree objects are expanded independently at each path. Depth and total-entry limits prevent unbounded traversal; if a non-recursive tree is also truncated, the sync fails closed.
- Historical baseline selection uses the stored head only when it is still reachable and historical ingestion already exists. Legacy full-history backfill starts empty; after a force-push, the baseline is reconstructed from the newest previously ingested ancestor still reachable on the new branch.
- Configured upstream/fork relations are compared after durable sync. Comparisons are pinned to both commit SHAs and classify each selected path as identical, modified, fork-only or upstream-only. Rows are immutable and idempotent.
- This comparison is deliberately not a semantic or security verdict. Both traffic-guard repositories retain independent repository IDs, commits and file provenance.


## Iteration 0.1.4-dev — initial provenance-aware analysis pipeline

Implemented:
- Repository manifest loading now retains and validates each entry's `semantics` and `outputs` fields; previously these policy fields were parsed but silently discarded.
- Added `indicator_observations`, an immutable per-file/per-commit record that captures source semantics, analyzer/policy version, classification, direction, confidence, raw-content SHA-256 and observation time. Existing aggregate `indicators` and `provenance` records remain available.
- Added migration 7 and a separate `analysis_run_keys` identity table for repository/commit/profile/analyzer-version; this preserves old analysis-run rows and avoids destructive deduplication. The effective analyzer version includes a digest of source semantics, so a policy change triggers a new run.
- Added `internal/analysis` to process all successfully ingested commits not yet analyzed by the active profile/version. Analysis writes each commit's indicators, provenance and run completion in one SQLite transaction, making retries idempotent.
- The GitHub worker now persists a separate analysis job after repository synchronization; the analysis-worker consumes it from its own queue. This is an initial generic analyzer rather than the complete profile-specific suite.
- Source-role policy keeps Russian subnet data as geographic reference, AntiScanner as candidate-only, Spamhaus as outbound destination intelligence, and BitTorrent/DHT data as network-behavior reference. No source semantics automatically marks an indicator malicious or triggers a ban.

Verification limits: standard-library analysis/extractor/job/GitHub-client tests pass. SQLite migration and analyzer SQL were smoke-tested against Python SQLite 3.46.1. Full Go tests, config package tests and worker/Asynq integration remain blocked by missing external Go module checksums and unavailable module download in this environment.


## Iteration 0.1.5-dev — Russian subnet range history and staging artifacts

Implemented:
- Added `ExtractPrefixes`, which accepts explicit IPv4/IPv6 CIDR prefixes, canonicalizes network addresses and excludes bare host IPs from subnet lists.
- Added SQLite migration 8 with `network_ranges` and append-only `network_range_observations`; per-file snapshots record additions and explicit removals while preserving old commit evidence.
- Wired the dedicated `sngvy/RussianSubnetsHandbook` path into analysis. Its CIDRs are kept out of generic IOC indicators.
- Added local `output/network-ranges/ipv4.txt` and `ipv6.txt` files plus JSONL provenance sidecars. Export reads the latest-head compatibility snapshot (`files`) so branch resets and current-head deletions are reflected in output; historical additions/removals remain in the append-only observation table. Checksums and validation metadata are recorded in `staging_artifacts`; repeated identical artifacts are not duplicated in the ledger.
- Artifact generation is gated by the two output names in the repository manifest and remains local-only. No CrowdSec, firewall, DNS or production configuration is changed.

Verification limits: the standalone network-range extractor tests pass; SQLite snapshot/removal and artifact-ledger SQL were smoke-tested against Python SQLite 3.46.1. Full Go tests remain blocked by missing external module checksums in `go.sum`; worker/Asynq and Docker integration are not verified in this environment.


## Iteration 0.1.6-dev — durable analysis stage separation

Implemented:
- GitHub sync no longer performs analysis inline. After a successful repository sync, it creates a durable `analysis:run` job through SQLite and the transactional outbox.
- Added `analysis-worker` mode and a separate Compose service subscribed only to the `analysis` Asynq queue; the regular worker subscribes only to `github`.
- Analysis tasks have their own durable execution lease, heartbeat, retry and terminal-state handling, reusing the same ownership protections as sync tasks.
- Stage handoff is idempotent across sync-worker retries. The key includes repository, triggering head commit, profile, analyzer version and source-semantics digest. The payload also carries the exact source-semantics value used when the sync stage accepted the task, so a later manifest edit cannot silently change a queued run. Reuse of an idempotency key with a different task/payload is rejected.
- RussianSubnetsHandbook artifact generation now runs in the analysis stage, not the GitHub sync process.

Known boundary: this separates sync and analysis but does not yet add separate workers for CrowdSec Hub, integrations, maintenance or notifications. Dead-letter inspection/replay remains an operator tooling gap.


## Iteration 0.1.7-dev — TrafficGuard capability-delta analysis

Implemented:
- Added schema migration 9 with `traffic_guard_semantic_deltas`, uniquely keyed by upstream/fork commit pair, path, feature and analyzer version.
- The analysis stage loads the immutable Git blob snapshots for the pinned `dotX12/traffic-guard` and `sngvy/traffic-guard` pair and records source/config feature evidence for firewall/ipset operations, IPv4/IPv6, list downloads, persistence, logging, lifecycle, privileged command execution and destructive firewall operations.
- Each row records both content hashes, both commit SHAs, matched pattern evidence and whether the signal is shared, added in the fork or missing in the fork. Markdown files are excluded from implementation signals.
- The stage runs after analysis of either member of the pair; no source repository history is merged.

Known boundary:
- This first pass is lexical and path-scoped, not AST/control-flow/data-flow analysis. It can miss aliases/wrappers and can match dead code or configuration examples. It does not prove runtime behavior, identify vulnerabilities or rate code as malicious. The next step is language-aware Go AST extraction and tests that connect feature evidence to call sites/configuration.
- No live clone/build/runtime test of the two GitHub repositories is performed by this local archive builder.


## Iteration 0.1.9 — ingestion and AST integrity hardening

Implemented in this archive:
- GitHub current-head file downloads are fetched and verified before the SQLite
  write transaction; database locks are not held across GitHub network calls.
- Git object SHA-1 is recomputed for current-head and historical blob downloads.
  Cached historical blobs are checked for Git SHA-1, raw byte size, and SHA-256.
- Repository manifest YAML is decoded with `KnownFields(true)` and validates
  single-document input, identifier shape, upstream references, glob syntax, and
  output uniqueness.
- AST reads verify Git object SHA-1, raw size, and SHA-256. Incomplete parses preserve
  diagnostics and partial facts but do not create confirmed comparison deltas.
- TrafficGuard AST analyzer version advanced to `trafficguard-go-ast-v2`;
  command execution recognition is more conservative and regression-tested.
- The old 0.1.8 payload, apply scripts, and duplicate application tree are
  retained under `.history/0.1.8/` and excluded from the active build tree.

Verification remains partial: the current environment cannot download Go 1.27.4
or uncached dependencies and has no Docker CLI. See `TEST-REPORT.md` for exact
passed and blocked checks.
