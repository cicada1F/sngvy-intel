# sngvy-intel 0.1.8-dev — TrafficGuard AST integration kit

This kit integrates the existing Go AST parser into the main `sngvy-intel`
application. It is an integration candidate, not a production release.

## Changes included

- Restores the root Go module path and dependencies from the preserved nested
  application snapshot (`sngvy-intel/go.mod`) and sets the Go directive to 1.27.4.
- Updates the Docker build stage from `golang:1.23-alpine` to
  `golang:1.27.4-alpine`, so the image builder satisfies the module's Go version.
- Updates the runtime image from end-of-life Alpine 3.21 to supported Alpine 3.24.
- Keeps the existing lexical TrafficGuard analyzer.
- Adds an AST stage that reads only immutable Git blob SHAs pinned in
  `repository_comparisons`; it parses `.go` files only and never refetches branch
  heads.
- Adds SQLite migration 10 with append-only AST file, fact, and delta tables.
- Wires AST comparison into the existing analysis worker.
- Persists parser diagnostics and parse-completeness flags. Missing referenced
  blobs are errors, not silently treated as empty source files.
- Adds unit/integration tests and a GitHub Actions workflow for formatting,
  tests, `go vet`, and an actual Docker image build. The workflow supports both
  automatic push/PR runs and manual `workflow_dispatch` runs.
- Preserves the nested `sngvy-intel/` snapshot; the script does not delete or
  rewrite it.

## Apply

1. Clone the current `cicada1F/sngvy-intel` repository and check out the intended
   branch. Do not apply this to an unrelated checkout.
2. Extract this kit next to the repository.
3. Run from the repository root:

   ```bash
   bash /path/to/sngvy-intel-0.1.8-ast-integration-kit/apply-integration.sh
   ```

The script verifies the expected module and source anchors before making
changes. It creates timestamped backups under `/tmp`, updates only the
application root, and leaves the nested snapshot intact.

## Verify after applying

Use Go 1.27.4, the project's documented target:

```bash
go version
go mod download
gofmt -w $(find cmd internal -type f -name '*.go')
go test ./...
go vet ./...
docker compose config --quiet
docker compose build
```

`docker compose build` only builds images; do not start or deploy the stack to
production as part of this verification. CrowdSec output remains local staging;
there are no automatic bans, firewall changes, or Remnawave account actions.

## Validation performed while preparing this kit

See `TEST-REPORT.md` for the exact commands, passed checks, and environment
limitations.

- Standalone AST package tests passed with Go 1.23.2.
- The new analysis and store packages passed local compile/vet checks using a
  temporary `Store` stub because the complete application tree and external Go
  modules were not available in this runtime. The new SQLite-backed integration
  tests were compiled but not executed here.
- Migration 10's three table definitions were executed against SQLite via
  Python's SQLite engine and validated.
- The apply script was exercised against a mock repository with the expected
  source anchors; it completed and updated the module, migration, worker,
  Dockerfile, README, VERSION, and payload files.
- Full application `go test ./...`, `go vet ./...`, Docker build, and GitHub CI
  have **not** been run. This runtime has Go 1.23.2, no cached project
  dependencies, no Docker CLI, and no outbound DNS/network access.

GitHub denied branch creation with HTTP 403 (`Resource not accessible by
integration`). No remote branch, commit, pull request, or `main` modification
was made. This archive is the locally prepared change set, not a claim that the
remote repository has already been updated.


## Integrated TrafficGuard AST stage

See `docs/TRAFFICGUARD_AST.md` for the data model, pinned-blob behavior, migration 10, idempotency, and analysis limits. The existing lexical analyzer remains enabled; AST observations are an additional layer.
