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

The current 0.1.0-dev archive implements only a subset. See `ROADMAP.md` for exact gaps. No production action is implicit in this architecture.
