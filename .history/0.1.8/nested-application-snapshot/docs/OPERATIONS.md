# Operations and recovery

## Startup order

1. Start Redis and wait for its health check.
2. Start API and worker.
3. Start scheduler after Redis and worker are healthy.
4. Start Telegram only after configuring its token and both allowlists.

## First synchronization

The manifest is inserted into SQLite by every process on startup. Run `docker compose run --rm api sync-all` to enqueue all 13 repositories. The worker persists latest commit metadata and snapshots selected text files.

## Backups

Use `scripts/backup.sh` against a quiescent local copy or a mounted database path. It uses SQLite's online backup API via the `sqlite3` CLI and verifies `PRAGMA integrity_check`. Back up Redis AOF separately if queue continuity is required; SQLite remains the durable business record.

## Recovery

- Redis unavailable: API readiness returns 503; restart Redis and then API/worker/scheduler.
- Worker unavailable: queued Asynq tasks remain in Redis while AOF persistence is enabled; restart the worker and inspect Asynq state.
- SQLite unavailable: stop writers, restore a verified SQLite backup, then restart services.
- GitHub API errors: Asynq retries task failures according to configured retry policy. Check token permissions and GitHub rate limits.

## Security

Do not expose Redis. API port is bound to host loopback. Keep `.env` outside version control. Telegram is disabled by default and refuses to start without explicit numeric user and chat allowlists. No production CrowdSec action is enabled.

### Durable worker execution leases

Workers acquire a SQLite execution lease before running a task. A duplicate Asynq delivery is acknowledged without repeating side effects while another worker owns a live lease. Workers renew the lease every 30 seconds; the lease duration is two minutes. If a worker exits unexpectedly, a later delivery may reclaim the lease after expiry. Only the current, unexpired lease owner may mark the job successful or record a failed attempt.

The lease mechanism is a duplicate-execution guard, not a substitute for idempotent handlers. External side effects must still use stable idempotency keys and transactional writes.
