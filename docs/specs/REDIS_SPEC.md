# REDIS_SPEC — Redis and Asynq contract

Status: target contract for 0.2.x; not all behavior is implemented in 0.1.2-dev.

## Responsibility boundary

SQLite is authoritative for accepted work, state transitions, audit, repository checkpoints, indicator history and provenance. Redis is disposable coordination: Asynq queues, short-lived locks, rate-limit counters, callback tokens and cache. A Redis loss must not erase accepted work or historical records.

## Topology and queues

Use one Redis 7.x service under Compose, private backend network only, AOF `appendfsync everysec`, periodic RDB snapshot, `maxmemory` sized from measured workload and `noeviction`. Do not use volatile eviction for Asynq keys. Require a password, health check, resource limits and persistent volume. Redis exporter must use a least-privilege ACL user where supported.

Queues and priorities:

| Queue | Priority | Consumer | Work |
|---|---:|---|---|
| `control` | 10 | control worker | small idempotent orchestration tasks |
| `github` | 7 | GitHub worker | metadata, commits, tree and file snapshots |
| `analysis` | 6 | analyzer worker | parse snapshots, normalize and validate indicators |
| `crowdsec` | 4 | Hub worker | catalogue sync, dependency checks and staging |
| `integrations` | 3 | integration worker | read-only Maltrail/RemnaAdmin collection |
| `maintenance` | 2 | maintenance worker | backup, verification and cleanup |
| `notifications` | 1 | notification worker | aggregation and Telegram delivery |

Never run all handlers in one unbounded process. Each process has an explicit queue allowlist and concurrency setting. Initial concurrency is 1–2 per worker; tune only after CPU/RAM and latency measurements.

## Task envelope

Every task has `task_id`, `task_type`, `schema_version`, `created_at`, `correlation_id`, `idempotency_key`, `attempt`, `requested_by`, and a typed payload. Reject unknown schema versions. Payloads contain identifiers, not credentials or file contents. Large content stays in SQLite/content-addressed storage.

Idempotency key is deterministic over operation and immutable inputs, e.g. `github-sync:<repo-id>:<target-ref>:<manifest-version>`. Asynq `Unique` is an optimization, not the durable idempotency guarantee. The handler must claim/record the idempotency key in SQLite under a transaction before side effects.

## Transactional outbox

API/Telegram transaction:
1. validate caller and request;
2. begin SQLite transaction;
3. insert `jobs` row in `accepted` state;
4. insert `outbox` row with unique idempotency key and serialized versioned payload;
5. append audit event;
6. commit;
7. return accepted job ID.

Dispatcher leases due outbox rows, enqueues to Asynq with deterministic task ID/unique option, then marks delivered. If it crashes after Redis enqueue but before marking delivered, it retries; worker idempotency prevents duplicate effects. If Redis is down, outbox remains pending and API can still accept bounded work. Apply an outbox backlog limit and return 503/429 before disk exhaustion.

## State machine

`accepted -> dispatching -> queued -> running -> retry_wait -> running -> succeeded | failed | dead_letter | cancelled`.
Every transition is append-only in `job_events`; `jobs.current_state` is a projection. Transition writes include timestamp, worker, attempt, sanitized error class and correlation ID. Never overwrite prior failure details.

## Retries and dead letters

Retry only transient failures: network timeout, HTTP 408/425/429/5xx, temporary DNS, Redis/SQLite busy. Do not retry invalid payloads, unsupported schemas, 401/403, missing repository or deterministic parse errors without a changed input. Exponential backoff with jitter and cap; respect `Retry-After`. After max attempts, archive in Asynq and mark durable state `dead_letter`. Preserve error history and original payload. Retry DLQ only by explicit operator action, with a new attempt lineage and same idempotency key unless the operator explicitly requests a new generation.

## Locks, rate limits and scheduler

Use Redis leases with random ownership token, bounded TTL and compare-and-delete release; renew only while owner token matches. Repository lock key includes repository ID. Lock expiry must not imply work completion; SQLite job lease/checkpoint is authoritative. GitHub rate limiting is per token and endpoint class; honor `X-RateLimit-Remaining`, `X-RateLimit-Reset` and `Retry-After`. Scheduler uses one leader lease and deterministic schedule IDs; duplicate scheduler instances must not create duplicate durable jobs.

## Recovery and operations

On startup, reconcile expired SQLite dispatch leases and pending outbox rows. Detect jobs stuck in `running` beyond task-specific timeout; only requeue after worker lease expiry and idempotency check. Redis restart must not lose accepted work. Monitor memory, fragmentation, evictions (must remain zero), connected clients, persistence status, queue depth/oldest age, retries, archived tasks and outbox lag. Alert on growing queue age, not just queue count.

## Security

Redis is never exposed publicly. Separate ACL users by service where practical. Do not log passwords, bot tokens, callback tokens or task payload secrets. Callback token TTL 60–120 seconds, one-use, bound to user/chat/message/action, atomically consumed.
