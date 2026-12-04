# sngvy-intel 0.1.9

`sngvy-intel` is a repository-intelligence pipeline built around immutable GitHub
snapshots, SQLite provenance, separate sync/analysis workers, and a durable
SQLite outbox. This release hardens the existing ingestion and TrafficGuard AST
comparison path. It is **not a production-ready security enforcement system**.

## Release highlights

- GitHub file downloads happen before the SQLite write transaction; slow API
  calls no longer hold the snapshot write lock.
- Every fetched current-head and historical blob is checked against its Git
  object SHA-1. Reused historical cache entries are also checked against Git
  object SHA-1, raw size, and SHA-256.
- Repository manifests use strict YAML decoding and reject unknown fields,
  multiple YAML documents, malformed glob patterns, invalid upstream names,
  duplicate repositories, and duplicate/empty output names.
- TrafficGuard AST analyzer version is `trafficguard-go-ast-v2`. Command
  recognition no longer treats arbitrary prose or lookalike executable names
  as shell commands; direct, shell-wrapped, `env`-wrapped, and `sudo`-wrapped
  command forms are handled conservatively.
- AST blob reads verify the immutable Git object SHA-1, raw size, and stored SHA-256.
  Partial parser results retain their diagnostics and facts, but do not produce
  confirmed upstream/fork deltas.
- Previous 0.1.8 integration-kit files and duplicate snapshots are preserved
  under `.history/0.1.8/`; they are not part of the active build tree.

## Architecture

- **SQLite** is the durable source of truth for repository state, immutable
  observations, analysis runs, jobs, outbox records, and audit history.
- **Redis/Asynq** transports work; it is not the authoritative job database.
- GitHub sync and analysis are separate worker stages.
- The upstream `dotX12/traffic-guard` and fork `sngvy/traffic-guard` remain
  independent repositories with pinned commit-pair comparisons.
- CrowdSec output is local staging only. No automatic IP blocking, firewall
  changes, production publishing, or Remnawave account actions are performed.

See `docs/ARCHITECTURE.md`, `docs/OPERATIONS.md`, `docs/ROADMAP.md`, and
`docs/specs/` for the detailed design and current implementation boundaries.

## Configuration and startup

1. Copy `.env.example` to `.env` and set `REDIS_PASSWORD`, plus a GitHub token
   with read access to the selected repositories. Telegram remains disabled by
   default.
2. Review `config/repositories/manifest.yaml`. Only repositories explicitly
   listed there are synchronized. Preserve the separate upstream/fork entries.
3. Review `config/config.yaml` and the loopback-only API port in Compose.
4. Verify and build without starting the stack:

   ```bash
   go version
   go mod download
   ./scripts/check.sh
   docker compose config --quiet
   docker compose build
   ```

5. For a deliberate deployment, start services separately and follow
   `docs/OPERATIONS.md`. The release archive itself does not deploy or change
   any external infrastructure.

## Tests and verification

The complete release gate is `go test ./...`, `go vet ./...`, formatting,
Compose validation, and Docker image build under Go 1.27.4. The authoring runtime
used for this archive has no outbound DNS/network access and cannot download the
required Go 1.27.4 toolchain or uncached modules. The exact checks that did run
and those that remain blocked are recorded in `TEST-REPORT.md`; do not interpret
this archive as having passed the full release gate.

## Historical artifacts

`.history/0.1.8/` contains the earlier integration candidate, its apply scripts,
AST overlay payload, and nested application snapshot for traceability. The
active build uses only the repository root (`go.mod`, `cmd/`, `internal/`,
`config/`).
