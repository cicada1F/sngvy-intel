# Changelog

## 0.1.7-dev — TrafficGuard capability-delta analysis

- Added migration 9 and `traffic_guard_semantic_deltas`, preserving pinned upstream/fork commits, per-path feature signals, evidence patterns, content hashes and analyzer version.
- Added a first evidence-based capability fingerprint for firewall operations, ipset, IPv4/IPv6, network-list downloads, systemd/firewall persistence, logging/aggregation, install/uninstall lifecycle, privileged command execution and destructive firewall operations.
- Analysis runs after either TrafficGuard repository's analysis task and consumes the already-ingested immutable blob snapshots; the two repositories remain separate sources.
- Markdown documentation is excluded from implementation feature detection to avoid treating README claims as code behavior.
- Added deterministic feature-signal tests.
- Important limitation: this is lexical source/config analysis, not AST/control-flow analysis, runtime validation, vulnerability detection or a security verdict. Presence/absence is not proof of actual behavior.

Verification: focused Go tests and `go vet` pass for analysis, intel, networkranges and GitHub sync packages. Full tests involving SQLite, Asynq, config and worker packages remain blocked by missing `go.sum` entries in this authoring environment; Docker runtime integration remains unverified.

## 0.1.6-dev — durable analysis stage separation

- Removed inline analysis from the GitHub sync worker; successful sync now hands off a durable `analysis:run` job through SQLite outbox.
- Added `analysis-worker` process mode and a dedicated Compose service subscribed to the `analysis` queue; the GitHub worker subscribes only to `github`.
- Added analysis task payloads and independent durable lease/heartbeat/retry handling using the common worker execution wrapper.
- Added idempotent stage handoff keyed by repository head, profile, analyzer version and source-policy digest; the task payload snapshots the exact semantics string, and mismatched task/payload reuse is rejected.
- Moved RussianSubnetsHandbook staging export into the analysis stage.

Verification remains subject to dependency limits: focused standard-library tests and static checks can run, but SQLite/Asynq worker integration requires the missing Go module checksums and a Docker-capable environment.

## 0.1.5-dev — Russian subnet range history and staging artifacts

- Added explicit CIDR-only extraction with canonical IPv4/IPv6 separation; bare IP addresses are excluded from subnet outputs.
- Added SQLite migration 8 and append-only per-file/per-commit network-range observations, including explicit absent records when a changed or deleted file no longer contains a previously observed prefix.
- Added a dedicated RussianSubnetsHandbook analysis path and excluded its ranges from generic IOC indicator aggregation.
- Added local IPv4/IPv6 text artifacts and JSONL provenance sidecars under `output/network-ranges/`, with SHA-256 ledger entries in `staging_artifacts`.
- Output generation is gated by the repository manifest and does not publish to CrowdSec or modify production systems.
- Added extractor tests for canonicalization, IPv4/IPv6 partitioning and exclusion of bare hosts.

Verification: standalone extractor tests pass; SQLite range-history and artifact-ledger SQL smoke tests pass on Python SQLite 3.46.1. Full Go tests remain blocked by missing `go.sum` entries for external modules; Docker and worker/Asynq integration remain unverified.

## 0.1.3-dev — Git tree recovery and upstream/fork comparison

- GitHub recursive tree responses marked `truncated` now trigger a bounded non-recursive subtree walk. Partial recursive results are discarded; the client fails closed if any non-recursive subtree is still truncated or safety limits are exceeded.
- Shared Git tree objects are expanded under each path prefix, preserving duplicate directory contents at distinct paths.
- Fixed historical backfill baseline selection: the current-head compatibility snapshot is no longer used as the baseline when rebuilding history from the beginning. After a branch rewrite, the diff baseline is reconstructed from the newest previously ingested ancestor still reachable on the new branch.
- Added immutable, commit-pinned path-level upstream/fork comparisons (`identical`, `modified`, `fork_only`, `upstream_only`) for configured relations such as `dotX12/traffic-guard` and `sngvy/traffic-guard`.
- Added `repository_comparisons` storage and schema migration marker 6. Comparisons are source-control metadata only and never imply maliciousness or IOC status.
- Added tests for recursive-tree fallback, shared subtree objects, historical baseline selection and deterministic fork comparison.

Verification note: focused standard-library Go packages pass. The complete dependency-backed suite remains blocked because the environment cannot resolve `proxy.golang.org`; Docker integration tests are unavailable in this environment.

## 0.1.2-dev — 2026-11-28

- Added immutable per-commit file observations for newly discovered Git history, including present-file records and deletion tombstones.
- Added content-addressed Git blob storage keyed by Git blob SHA; each unique blob is downloaded once and reused across commits.
- Added durable commit-ingestion markers so commits with no selected files are still marked complete and historical backfills are restart-safe.
- Added a one-time full-history backfill path for databases upgraded from 0.1.1-dev, which previously retained commit metadata but only latest-head file snapshots.
- Added tests for deletion-diff semantics; historical ingestion remains fail-closed on truncated trees.

## 0.1.1-dev — 2026-11-28

- Added paginated GitHub commit history retrieval and immutable commit metadata persistence.
- Incremental sync stops at the last successfully synchronized head instead of rereading the full history on every run.
- Added Git Blob API retrieval for current-head files larger than 512 KiB, with a bounded response size aligned to GitHub's 100 MiB blob limit.
- Added lossless non-UTF-8 file storage using base64 and explicit `content_encoding` metadata.
- Added raw-content SHA-256 metadata and SQLite migration 3 for existing databases.
- Added tests for pagination parameters, Git Blob responses, wrapped base64, binary round trips and UTF-8 preservation.
- Documented that historical commit metadata is retained, while per-commit file diffs and file snapshots remain unfinished.

## 0.1.0-dev

- Initial development prototype with SQLite/Redis/Asynq job pipeline, transactional outbox, durable worker execution leases, GitHub latest-head snapshots, repository manifest, initial IOC extraction and CrowdSec staging foundation.


## 0.1.3-dev — Git tree recovery and upstream/fork comparison

- GitHub recursive tree responses marked `truncated` now trigger a bounded non-recursive subtree walk. Partial recursive results are discarded; the client fails closed if any non-recursive subtree is still truncated or safety limits are exceeded.
- Shared Git tree objects are expanded under each path prefix, preserving duplicate directory contents at distinct paths.
- Fixed historical backfill baseline selection: the current-head compatibility snapshot is no longer used as the baseline when rebuilding history from the beginning. After a branch rewrite, the diff baseline is reconstructed from the newest previously ingested ancestor still reachable on the new branch.
- Added immutable, commit-pinned path-level upstream/fork comparisons (`identical`, `modified`, `fork_only`, `upstream_only`) for configured relations such as `dotX12/traffic-guard` and `sngvy/traffic-guard`.
- Added `repository_comparisons` storage and schema migration marker 6. Comparisons are source-control metadata only and never imply maliciousness or IOC status.
- Added tests for recursive-tree fallback, shared subtree objects, historical baseline selection and deterministic fork comparison.

Verification note: focused standard-library Go packages pass. The complete dependency-backed suite remains blocked because the environment cannot resolve `proxy.golang.org`; Docker integration tests are unavailable in this environment.


## 0.1.4-dev

- Manifest loader now retains and validates `semantics` and `outputs` instead of silently discarding them.
- Added migration 7 and immutable `indicator_observations` with per-file/per-commit provenance, source semantics, analyzer/policy version, classification, direction, confidence and content SHA-256.
- Added idempotent initial analysis runner over all ingested commits, keyed by repository/commit/profile/analyzer version.
- Integrated the initial analysis runner after GitHub repository sync.
- Preserved source distinctions: geographic ranges, AntiScanner candidates, Spamhaus outbound destinations and BitTorrent/DHT network-behavior references are not auto-classified as malicious and cannot trigger enforcement.
