# sngvy-intel 0.1.9 — verification report

## Environment

- Project target: Go 1.27.4 (declared in `go.mod`).
- Available local compiler: Go 1.23.2.
- Outbound DNS/network: unavailable; Go toolchain and uncached module downloads
  fail against `proxy.golang.org`.
- Docker CLI: unavailable in this runtime.

## Checks completed

- ZIP input integrity checked before extraction.
- `gofmt` run across all active Go source and test files.
- `go test` passed for `internal/trafficguardast`, `internal/githubsync`,
  `internal/github`, and `internal/analyzers/networkranges` using the locally
  available Go 1.23.2 compiler with a temporary local-only `go` directive
  downgrade. The committed `go.mod` remains at Go 1.27.4.
- `go vet` passed for the same four packages under that compatibility run.
- `go build` passed for `internal/analysis`, `internal/githubsync`, and
  `internal/trafficguardast` under the same local-only Go 1.23.2 compatibility
  run.
- The Git blob SHA regression test passed, including rejection of modified
  content; AST command-classifier regression tests also passed.
- `internal/config`, `internal/analysis`, and `internal/store` test packages
  compiled with `-run '^$'` using temporary local compile stubs for unavailable
  YAML/SQLite modules. No tests were executed in this stubbed run. `go vet`
  also passed for those packages with the same stubs.
- Migration 10 DDL executed successfully in Python SQLite and created all three
  AST tables.
- PyYAML 6.0.3 parsed `config/config.yaml`, the repository manifest,
  `docker-compose.yml`, and the GitHub Actions workflow successfully.
- `sh -n` passed for the active shell scripts.
- `gofmt -l` reported no unformatted active Go files after the changes.

## Checks not completed

- Full `go test ./...` and `go vet ./...` under Go 1.27.4.
- Dependency-backed tests for `internal/config`, `internal/store`, worker,
  dispatcher, API, and Telegram packages; required modules were not cached.
- SQLite-backed AST integration tests using `modernc.org/sqlite`.
- Full GitHub API integration and history sync against live repositories.
- Docker Compose validation and Docker image build.
- GitHub Actions CI run.

These are environment limitations, not successful checks. The release is a
locally modified and partially verified source archive; the full release gate
must run in an environment with Go 1.27.4, module-proxy access, and Docker.

## Safety boundaries retained

- Only repositories explicitly listed in `config/repositories/manifest.yaml`
  are eligible for synchronization.
- `dotX12/traffic-guard` and `sngvy/traffic-guard` remain separate histories.
- CrowdSec outputs remain staging-only.
- No automatic IP bans, firewall changes, production publishing, or Remnawave
  user/account actions are included.
