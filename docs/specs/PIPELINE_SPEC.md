# PIPELINE_SPEC — collection, analysis and publication

## Pipeline stages

1. Manifest validation and repository inventory.
2. GitHub metadata/branch/rate-limit collection.
3. Commit history catch-up with bounded batches and parent relationships.
4. Tree reconciliation; reject truncated trees.
5. Fetch only changed files by Git blob SHA; immutable snapshots and deletion tombstones.
6. Profile-specific analyzers over selected paths.
7. Typed extraction, normalization and validation.
8. Confidence/classification with source semantics and independent provenance.

Initial implementation note (0.1.4-dev): a generic UTF-8 text analyzer processes every ingested commit after GitHub sync. It writes analysis-run identity, aggregate indicators, per-file provenance and immutable source-specific indicator observations in a single transaction. Repository semantics are retained from the manifest. This is not yet a full profile-specific analyzer suite. Since 0.1.6-dev it runs as a separate durable analysis queue stage after GitHub sync.

0.1.5-dev adds a dedicated `RussianSubnetsHandbook` profile path: explicit CIDR prefixes only, canonical IPv4/IPv6 separation, per-file/commit presence and removal observations, and local text artifacts plus JSONL provenance sidecars under `output/network-ranges/`. Current artifacts are generated from the latest-head compatibility snapshot so branch changes and deletions are reflected; history remains append-only. These are reviewable staging outputs; they do not update CrowdSec or production firewall state.
9. Deduplication without provenance loss.
10. Reports and staging artifact generation.
11. Staging validation, diff and human review; no production installation.

Each stage is independently retryable and idempotent. Persist stage checkpoints and lineage. Never advance repository checkpoint after a partial tree/file fetch failure.

## Repository profiles

Every repository has a manifest with exact owner/name, tracked branch policy, analyzer profile, include/exclude globs, maximum file size, upstream relation, source semantics and output types. New repositories are proposed and validated, then explicitly approved before entering the active scope. Both traffic-guard repositories remain distinct; upstream/fork comparison is a separate analyzer.

## Source-specific rules

- `RussianSubnetsHandbook`: extract all valid IPv4/IPv6 ranges into a separate reference artifact with additions/deletions and provenance. Geography is not maliciousness; never auto-ban.
- `AntiScanner`: candidates only. A candidate is not a ban decision; corroboration and freshness policy required.
- `SpamhausBlocker`: outbound destination intelligence; never merge with inbound source IOC without preserving direction and role.
- `BitBlockerInstaller`: distinguish BitTorrent peers, DHT bootstrap and protocol metadata. DHT bootstrap is not malicious by default. Do not infer VPN user identity from central packet visibility; per-node Xray/nDPI correlation belongs to RemnaAdmin Node Agent.
- `NLBInstaller`, `EthOptimizer`, `VPSCleanupInstaller`, `TCPOptimizer`, `OOMProtector`, `TORGuardInstaller`, `IPSUMInstaller`: inspect behavior and configuration; do not fabricate IOC when none exists.
- `traffic-guard`: preserve upstream and fork histories independently.

## CrowdSec Hub

Catalogue scope includes collections, parsers, scenarios, postoverflows, AppSec configs/rules and dependencies. Record upstream commit, path, raw checksum, metadata, dependency graph and every observed version. Diff additions/modifications/deletions. Validate syntax and dependency closure in isolated staging. Never run production `cscli hub update/install/upgrade` from this service.


### 0.1.6-dev stage handoff

The GitHub sync worker persists an `analysis:run` job through the SQLite outbox after successful sync. The idempotency key includes repository, triggering head commit, profile, analyzer version and source-policy digest. The payload snapshots the exact semantics string so manifest changes do not mutate already accepted analysis work. The dispatcher routes this task to the `analysis` queue, consumed by the separate `analysis-worker` Compose service. Each stage owns an independent durable execution lease and retry lifecycle.


## TrafficGuard upstream/fork analysis (0.1.7-dev)

After either TrafficGuard repository's normal analysis task, the analyzer reads the immutable blobs referenced by the latest stored pinned comparison rows. It emits lexical capability evidence per changed/compared path into `traffic_guard_semantic_deltas`. The two repositories remain independent; no commit or file history is copied between them. Feature labels describe recognizable source/config patterns only. They are not vulnerability classifications, runtime attestations or automatic enforcement inputs. Markdown is excluded from implementation-signal matching.
