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

The current 0.1.2-dev archive implements only a subset. See `ROADMAP.md` for exact gaps. No production action is implicit in this architecture.


## GitHub history boundary in 0.1.2-dev

Commit metadata is paginated and retained immutably. For every newly discovered commit, selected path state is materialized in `file_observations`, including add/modify presence and deletion tombstones. Git blob bytes are stored once in `content_blobs` by Git blob SHA and reused across commits. `commit_ingestions` is the durable completion marker, including for commits with no selected files. The first run after upgrading from 0.1.1-dev backfills reachable history because that release retained commit metadata but only materialized the latest file snapshot. See `ROADMAP.md` for limits: recursive tree truncation still fails closed, and upstream/fork semantic analysis is not implemented.


## Upstream/fork comparison (0.1.3-dev)

After a repository snapshot commits, the syncer checks configured upstream relations touching that repository. When both sides have durable heads, it compares selected path-to-Git-blob-SHA maps and appends a commit-pinned `repository_comparisons` record for each path. Missing counterpart snapshots are treated as pending and retried when either side is synchronized later. The result is a path-level divergence inventory, not a semantic diff or security classification.
