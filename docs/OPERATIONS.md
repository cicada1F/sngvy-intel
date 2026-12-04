# Operations and recovery

## Startup order

1. Start Redis and wait for its health check.
2. Start API, GitHub `worker`, and `analysis-worker`. The GitHub worker consumes only the `github` queue; `analysis-worker` consumes only the `analysis` queue.
3. Start dispatcher so SQLite outbox jobs are delivered to Redis/Asynq.
4. Start scheduler after both worker stages and dispatcher are healthy.
5. Start Telegram only after configuring its token and both allowlists.

## First synchronization

The manifest is inserted into SQLite by every process on startup. Run `docker compose run --rm api sync-all` to enqueue all 13 repositories. The GitHub worker persists commit metadata and immutable selected-file observations, verifies Git blob object IDs, then accepts a durable analysis job through SQLite outbox. The analysis worker processes pending commits and writes repository-specific staging artifacts.

## Backups

Use `scripts/backup.sh` against a quiescent local copy or a mounted database path. It uses SQLite's online backup API via the `sqlite3` CLI and verifies `PRAGMA integrity_check`. Back up Redis AOF separately if queue continuity is required; SQLite remains the durable business record.

## Recovery

- Redis unavailable: SQLite-backed API readiness may still return ready because job acceptance is durable in SQLite. The dispatcher will retry outbox delivery; restore Redis and monitor outbox age/backlog.
- GitHub worker unavailable: queued `github` tasks remain in Redis while AOF persistence is enabled; restart the GitHub worker.
- Analysis worker unavailable: queued `analysis` tasks remain in Redis while AOF persistence is enabled; restart `analysis-worker`. The sync stage may already be marked successful because the analysis handoff is durable in SQLite outbox.
- Analysis job dead-lettered: inspect the durable job/outbox rows; operator DLQ replay is not yet implemented.
- SQLite unavailable: stop writers, restore a verified SQLite backup, then restart services.
- GitHub API errors: Asynq retries task failures according to configured retry policy. Check token permissions and GitHub rate limits.

## Security

Do not expose Redis. API port is bound to host loopback. Keep `.env` outside version control. Telegram is disabled by default and refuses to start without explicit numeric user and chat allowlists. No production CrowdSec action is enabled.

### Durable worker execution leases

Workers acquire a SQLite execution lease before running a task. A duplicate Asynq delivery is acknowledged without repeating side effects while another worker owns a live lease. Workers renew the lease every 30 seconds; the lease duration is two minutes. If a worker exits unexpectedly, a later delivery may reclaim the lease after expiry. Only the current, unexpired lease owner may mark the job successful or record a failed attempt.

The lease mechanism is a duplicate-execution guard, not a substitute for idempotent handlers. External side effects must still use stable idempotency keys and transactional writes.


### Separate pipeline stages

The GitHub sync and analysis workers are independent Compose services. Sync completion means the GitHub snapshot was stored and a durable analysis job was accepted; it does not mean analysis has completed. Monitor the analysis queue and the corresponding SQLite job state separately. The analysis stage has its own execution lease, heartbeat and retry policy.


### 0.1.9 verification notes

Run `./scripts/check.sh` with the Go version declared by `go.mod` (1.27.4). It
checks formatting without modifying files, then runs the full test suite and
`go vet`. Before building or deploying, also run `docker compose config --quiet`
and `docker compose build`. A local compatibility test under an older Go version
is not a substitute for this release gate.
