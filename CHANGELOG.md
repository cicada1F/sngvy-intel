# Changelog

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
