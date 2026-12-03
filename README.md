# sngvy-intel

**Version:** 0.1.0-dev (prototype snapshot; not production-ready)

Repository intelligence platform for the 13 agreed GitHub repositories, IOC extraction/provenance, CrowdSec staging and a future unified Telegram control plane.

## Important status notice

This archive is an early prototype. The detailed design contracts are in `docs/specs/`; they describe the target system, not a claim that every feature is already implemented. Known implementation gaps are listed in `docs/ROADMAP.md`. The API, CLI and Telegram sync command now persist work through a SQLite transactional outbox; a separate `dispatcher` process delivers it to Asynq using the durable job ID. The dispatcher retries delivery and atomically dead-letters outbox rows after 12 failed attempts; the worker records retry_wait and final dead_letter states. This is not yet a fully fault-verified delivery guarantee. Workers now acquire SQLite execution leases, renew them during long-running GitHub sync, suppress duplicate active deliveries and reject completion/failure writes from stale lease owners. The snapshot still lacks fully separated stage-specific workers, complete CrowdSec Hub catalogue support, production-grade Telegram RBAC/callback protection and DLQ operator replay, Maltrail/RemnaAdmin connectors and complete acceptance/fault-injection coverage.

## Fixed project decisions

- 13 repositories, including separate `dotX12/traffic-guard` upstream and `sngvy/traffic-guard` fork.
- Redis deployed via Docker Compose.
- Go workers are separate processes by pipeline stage (target architecture).
- SQLite is the durable source of truth; Redis is coordination/queue/cache.
- Full history and provenance are required.
- CrowdSec publication is staging-only; never auto-install or enable in production.
- No automatic IP bans, production firewall/DNS changes or Remnawave account actions.

## Repository manifests

`config/repositories/manifest.yaml` contains all 13 repository profiles and source-specific semantics. `config/policies/intelligence.yaml` prevents geographic ranges, AntiScanner candidates, Spamhaus outbound destinations and BitTorrent DHT bootstrap infrastructure from being conflated into a generic malicious-IP list.

## Build and test

Requires the Go version declared in `go.mod` and network access to the Go module proxy on a clean environment. This authoring environment has Go 1.23.2, while the agreed target toolchain is Go 1.27.4, and Docker is unavailable; therefore the full dependency-backed test suite and Compose runtime have not been verified here.

```bash
gofmt -w ./cmd ./internal
go test ./...
go vet ./...
```

Compose deployment instructions are provisional until the Compose stack and health checks are validated on the target host. Do not deploy this prototype into production.

## Specifications

- `docs/specs/REDIS_SPEC.md`
- `docs/specs/GO_SPEC.md`
- `docs/specs/DATABASE_SPEC.md`
- `docs/specs/DOCKER_SPEC.md`
- `docs/specs/PIPELINE_SPEC.md`
- `docs/specs/TELEGRAM_SPEC.md`
- `docs/specs/INTEGRATIONS_SPEC.md`
- `docs/specs/TESTING_SPEC.md`

## Safety boundaries

- `AntiScanner` records are candidate intelligence, not automatic bans.
- Russian subnet data is geographic/reference data, not maliciousness.
- Spamhaus outbound destinations stay distinct from inbound source IOC.
- BitTorrent DHT bootstrap addresses are not malicious by default.
- Central packet mirroring does not identify a VPN account; RemnaAdmin Node Agent's per-node nDPI/Xray correlation is the attribution path.
- CrowdSec Hub assets are generated only into local staging.

### GitHub ingestion foundation

The `internal/githubsync` package provides a transactional latest-commit snapshot engine. It resolves automatic default branches, applies the authoritative repository include/exclude patterns loaded from `config/repositories/manifest.yaml`, skips unchanged Git blobs, stores changed file observations and deletion tombstones, and refuses truncated Git trees. The Asynq worker is wired to this shared engine. Files larger than 512 KiB are skipped intentionally; paginated commit catch-up, binary-safe blob storage, oversized-blob fallback and upstream/fork semantic comparison remain incomplete.
