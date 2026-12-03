# GO_SPEC — process and package contracts

Status: target implementation contract; 0.1.0-dev contains only a subset.

## Process modes

Build one binary with explicit subcommands, but deploy independent processes: `api`, `dispatcher`, `worker-github`, `worker-analysis`, `worker-crowdsec`, `worker-integrations`, `worker-maintenance`, `worker-notifications`, `scheduler`, and optional `telegram`. Each process has a distinct queue allowlist, concurrency and health heartbeat. Telegram polling must have exactly one active instance.

## Package boundaries

- `config`: strict YAML/env decoding, validation, redaction.
- `storage`: SQLite connection, versioned migrations, repository interfaces, transaction helpers.
- `jobs`: task envelope, state machine, outbox, durable idempotency.
- `queue`: Asynq adapter only; no business logic.
- `github`: API client, pagination, rate-limit parsing, repository/commit/tree/file DTOs.
- `collectors`: source-specific collectors; no cross-source classification assumptions.
- `profiles`: manifests, path globs, limits, source semantics.
- `analyzers`: pure transformations over immutable file snapshots.
- `intelligence`: validators, normalizers, confidence, deduplication and provenance.
- `integrations`: CrowdSec, Maltrail, RemnaAdmin adapters with narrow interfaces.
- `publisher`: deterministic staging artifact generation and validation only.
- `telegram`: gateway, auth/RBAC, callbacks, handlers, notification delivery.
- `observability`: metrics, structured logs, health and diagnostics.

Handlers depend on interfaces, not concrete Redis/SQLite clients. No shell execution from request data. Context cancellation must propagate to every network/database operation. All network clients have timeouts and bounded response bodies.

## Worker contracts

A worker validates schema version, claims idempotency, acquires a scoped lease, loads immutable inputs, writes results transactionally, appends job events, and releases its lease. It must be safe to run twice. A handler returns typed retryable/permanent errors; the queue adapter maps them to retry policy. Worker shutdown drains current task up to configured grace period and then exits.

## GitHub collection

Use conditional requests/ETags where supported, pagination for all list endpoints, explicit API version and user agent, token-aware rate limit. Resolve default branch via repository metadata. Treat truncated Git trees as incomplete and do not reconcile deletions from them. Use blob SHA to skip unchanged content. Bound file size and total bytes per repository. Keep binary/large files metadata-only. Record fetch failures and retryable status without advancing a checkpoint.

## Resource bounds

Configurable maximum: concurrent API requests, file bytes, repository bytes per run, commits per catch-up batch, response body size, analyzer memory, regex execution inputs and task duration. No unbounded goroutine fan-out. Defaults must be conservative and measured on the target VPS.

## Errors and logs

Structured logs include timestamp, level, service, worker, job ID, correlation ID, repository ID and error class. Never include tokens, authorization headers, full private config or arbitrary content. Panic recovery records failure and lets process supervision restart the worker; it must not silently mark the task successful.
