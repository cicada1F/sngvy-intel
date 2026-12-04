# TESTING_SPEC

## Test layers

- Unit: validators, normalizers, confidence, profile matching, state machine, idempotency key generation, callback authorization, CIDR matching.
- Component: SQLite migrations/transactions, outbox crash windows, Redis/Asynq retry and uniqueness, GitHub pagination/rate-limit, CrowdSec LAPI mock, Telegram update/callback mock.
- Integration: disposable Redis and SQLite; no production credentials.
- Acceptance: 13-repository manifest completeness; unchanged file skipped; modified file snapshot appended; deleted file tombstone; truncated tree does not delete; duplicate task does not duplicate side effects; Redis unavailable leaves durable outbox; replayed callback rejected; broad CIDR needs two-person approval; staging output never invokes production install.
- Fault injection: kill dispatcher after enqueue before ack; Redis restart; worker SIGKILL mid-task; SQLite busy/full; GitHub 403/429/5xx; DNS timeout; malformed Git tree; disk pressure; Telegram duplicate update.
- Security: unauthorized user/chat, role downgrade, callback replay, forged parameters, token redaction, path traversal, archive bombs, oversized API response, SQL injection attempts.
- Load: queue growth, bounded concurrency, memory ceilings, long-running repository catch-up, Telegram notification storms.

## Release gates

`gofmt`, `go vet`, unit and integration suites, migration upgrade test from previous schema, Compose config validation, container vulnerability scan, backup restore verification, and staging-only assertion must pass. Test results are recorded with commit/build identity. A feature is not complete because its package compiles; its acceptance cases must pass.
