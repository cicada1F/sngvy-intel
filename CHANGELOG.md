# Changelog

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
