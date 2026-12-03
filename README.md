# sngvy-intel

**Version: 0.1.7-dev**

**Status:** development prototype; not production-ready

Repository intelligence platform for the 13 agreed GitHub repositories, IOC extraction/provenance, CrowdSec staging and a future unified Telegram control plane.

## Important status notice

This archive is an early prototype. The detailed design contracts are in `docs/specs/`; they describe the target system, not a claim that every feature is already implemented. Known implementation gaps are listed in `docs/ROADMAP.md`. The API, CLI and Telegram sync command now persist work through a SQLite transactional outbox; a separate `dispatcher` process delivers it to Asynq using the durable job ID. The dispatcher retries delivery and atomically dead-letters outbox rows after 12 failed attempts; the worker records retry_wait and final dead_letter states. This is not yet a fully fault-verified delivery guarantee. Workers now acquire SQLite execution leases, renew them during long-running GitHub sync, suppress duplicate active deliveries and reject completion/failure writes from stale lease owners. The initial analysis runner now consumes every ingested commit and writes source-aware indicator observations and provenance. RussianSubnetsHandbook has a dedicated CIDR history and local IPv4/IPv6 staging export, while most repositories still use the generic text analyzer. Since 0.1.6-dev, analysis runs in a separate durable queue worker rather than inline in the GitHub sync worker. Version 0.1.7-dev adds an evidence-based capability-delta pass for the distinct TrafficGuard upstream/fork pair: it fingerprints firewall, ipset, IPv4/IPv6, download, persistence, logging, lifecycle and privileged-command patterns in source/config files and records whether each signal is shared, fork-added or missing in the fork. These are lexical source indicators, not AST-level proof, runtime verification, vulnerability findings or safety verdicts. The snapshot now separates GitHub sync and analysis workers but still lacks stage-specific CrowdSec/integration workers, complete CrowdSec Hub catalogue support, production-grade Telegram RBAC/callback protection and DLQ operator replay, Maltrail/RemnaAdmin connectors and complete acceptance/fault-injection coverage.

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

### GitHub ingestion — 0.1.2-dev

The `internal/githubsync` package paginates reachable commit history and stores immutable commit metadata. For each newly discovered commit, it now retrieves that commit's tree and records immutable path-level observations (`present` and `deleted`) in `file_observations`. Unique Git blobs are fetched once and stored in `content_blobs`, keyed by Git blob SHA; each path observation points to the blob used by that commit. `commit_ingestions` marks completed commits, including commits with no selected files, so retries are idempotent. A database upgraded from 0.1.1-dev performs a one-time backfill because that version stored commit metadata but only materialized the latest file snapshot.

The manifest include/exclude rules apply to every commit. Historical tree truncation fails closed rather than silently persisting incomplete history. Blob retrieval supports GitHub's 100 MiB object ceiling; non-UTF-8 bytes are stored losslessly as base64 with explicit encoding and SHA-256 of the original bytes. The first historical backfill can be API-intensive because it requests one tree per commit and fetches each previously unseen blob.

Still incomplete: non-recursive subtree fallback for truncated trees, upstream/fork semantic comparison, analyzer-driven provenance extraction, and SQL/Asynq integration fault tests. A history longer than the configured safety ceiling fails rather than being reported as complete.
## Historical GitHub file history (0.1.2-dev)

The GitHub sync pipeline now stores per-commit path observations in `file_observations`, including deletion tombstones. Unique Git blobs are retained once in `content_blobs` and reused by Git blob SHA. `commit_ingestions` records completed commits, including commits with no selected files, so a retry does not repeat completed history. Upgrading a 0.1.1-dev database triggers a one-time backfill of reachable commit trees because earlier versions stored commit metadata but only the latest file snapshot. This first backfill can be API-intensive. Recursive trees that GitHub marks as truncated still fail closed; subtree fallback remains future work.


## 0.1.3-dev changes

Large repositories whose recursive Git Trees response is truncated are now traversed through non-recursive subtree requests with depth and entry safety limits. The syncer also avoids using a latest-head snapshot as the baseline during legacy full-history backfills. Configured upstream/fork pairs are compared by pinned commit and path, with immutable classifications stored in `repository_comparisons`; these classifications describe code divergence only and are not security verdicts.


### Initial analysis pipeline — 0.1.4-dev

After a successful GitHub sync, the worker analyzes all commits with completed file ingestion that do not yet have a successful run for the current profile/analyzer version. Text files are scanned for typed indicators; binary files are skipped unless their decoded bytes are valid UTF-8. Aggregate indicators are deduplicated by kind/value/direction, while `indicator_observations` and `provenance` retain repository, path, commit, source semantics, analyzer/policy version and content SHA-256. A digest of the manifest source semantics participates in the effective analyzer version so policy changes trigger re-analysis. Manifest semantics are authoritative: Russian subnet data remains geographic reference data, AntiScanner remains candidate-only, Spamhaus remains outbound destination intelligence, and BitTorrent/DHT references are not auto-classified as malicious. No automatic enforcement is performed.


### Russian subnet range artifacts — 0.1.5-dev

The `sngvy/RussianSubnetsHandbook` profile extracts explicit CIDR prefixes only, normalizes them, and keeps IPv4 and IPv6 separate. Bare IP addresses are not included in the subnet lists. Each source-file/commit observation is retained, including `absent` events when a changed or deleted file removes a range. Local outputs are written to `output/network-ranges/`: `ipv4.txt`, `ipv6.txt`, and JSONL provenance sidecars. The artifacts are local review material only; they are not automatically installed into CrowdSec or any production firewall. They are generated by the dedicated analysis worker after the sync stage hands off a durable analysis job.


### Separate analysis worker — 0.1.6-dev

GitHub synchronization and analysis now run in separate queue stages. The sync worker writes an idempotent `analysis:run` job, including the accepted source-semantics snapshot, to the SQLite outbox; the dispatcher publishes it to the `analysis` queue, and the `analysis-worker` service processes it with its own execution lease and retries. The Compose stack now includes this service. CrowdSec Hub, external integrations, maintenance and notification stages remain future work.


### TrafficGuard upstream/fork capability comparison — 0.1.7-dev

For the pinned `dotX12/traffic-guard` upstream and `sngvy/traffic-guard` fork commit pair, the analysis stage now reads the already-ingested source/config blobs and records evidence-backed feature signals per path. Initial signal families cover iptables, ip6tables, ipset, list downloads, IPv4/IPv6 support, systemd/firewall persistence, logging/aggregation, install/uninstall lifecycle, privileged command execution and destructive firewall operations. Results are stored in `traffic_guard_semantic_deltas` with both commit SHAs, file path, evidence patterns and source content hashes. Markdown documentation is excluded from implementation-signal detection. A signal is only a lexical indicator: it does not prove that code is reachable, functional, secure or executed.
