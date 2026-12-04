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

The 0.1.9 archive implements GitHub sync and analysis as separate queue stages; CrowdSec, integration, maintenance and notification workers remain target components. See `ROADMAP.md` for exact gaps. No production action is implicit in this architecture.


## GitHub history boundary

Commit metadata is paginated and retained immutably. For every newly discovered commit, selected path state is materialized in `file_observations`, including add/modify presence and deletion tombstones. Git blob bytes are stored once in `content_blobs` by Git blob SHA and reused across commits. `commit_ingestions` is the durable completion marker, including for commits with no selected files. The first run after upgrading from 0.1.1-dev backfills reachable history because that release retained commit metadata but only materialized the latest file snapshot. See `ROADMAP.md` for limits: recursive tree truncation still fails closed, and upstream/fork semantic analysis is not implemented.


## Upstream/fork comparison

After a repository snapshot commits, the syncer checks configured upstream relations touching that repository. When both sides have durable heads, it compares selected path-to-Git-blob-SHA maps and appends a commit-pinned `repository_comparisons` record for each path. Missing counterpart snapshots are treated as pending and retried when either side is synchronized later. The base result is a path-level divergence inventory, not a complete semantic diff or security classification. TrafficGuard additionally receives the bounded, syntax-tree AST observations described in `TRAFFICGUARD_AST.md`.


## Implemented stage handoff

```text
API / CLI / Telegram / Scheduler
          |
          v
   SQLite jobs + outbox <---- GitHub worker
          |                         |
          v                         | after successful sync
      Dispatcher                   v
          |                SQLite analysis job + outbox
          v                         |
     Redis / Asynq                  v
       | github queue          Dispatcher
       v                         |
  GitHub worker                  v
                         Redis / Asynq analysis queue
                                  |
                                  v
                           analysis-worker
                                  |
                                  v
                       SQLite analysis/provenance
                       local staging artifacts
```

The sync worker acknowledges its job after the analysis request is durably accepted, not after analysis finishes. Each worker stage has its own execution lease and retry lifecycle.


## 0.1.9 integrity boundaries

Current-head and historical GitHub blobs are verified against their Git object
SHA-1 before persistence. Historical cache reuse additionally verifies raw
size and SHA-256. Network downloads complete before the current-head SQLite
write transaction begins. The TrafficGuard AST stage reads only commit-pinned
blob records and verifies both Git object SHA-1 and stored SHA-256 before
parsing. Incomplete parser results remain observable but are excluded from
confirmed delta generation.
