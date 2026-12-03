# Architecture

See `specs/` for the normative contracts. Runtime topology target:

```text
GitHub API ──> github collector ──> immutable snapshots ──> analyzers ──> indicators/provenance
CrowdSec Hub ─────────────────────────────────────────────> catalogue history ──> staging
Maltrail logs/API ────────────────────────────────────────> external observations
RemnaAdmin API ───────────────────────────────────────────> read-only node/violation history

Telegram/API ──> SQLite jobs + transactional outbox ──> dispatcher ──> Redis/Asynq
                                                        ├─ github workers
                                                        ├─ analysis workers
                                                        ├─ CrowdSec workers
                                                        ├─ integration workers
                                                        ├─ maintenance workers
                                                        └─ notification workers

SQLite = durable source of truth; Redis = coordination/queue/cache only.
```

The current 0.1.1-dev archive implements only a subset. See `ROADMAP.md` for exact gaps. No production action is implicit in this architecture.


## GitHub history boundary in 0.1.1-dev

Commit metadata is paginated and retained immutably. The file snapshot stage still stores the latest selected head only. It must not be interpreted as a complete per-commit file history: the next ingestion stage must enumerate commit diffs and append path-level add/modify/delete observations with commit provenance. Non-UTF-8 blobs are base64 encoded in `files.content` and marked with `files.content_encoding`; `files.content_sha256` hashes the decoded original bytes.
