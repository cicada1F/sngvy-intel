# sngvy-intel 0.1.8-dev integration candidate — test report

Run date: 2026-12-03 (UTC)

## Passed in this runtime

- `go test ./...` for standalone `internal/trafficguardast` using Go 1.23.2.
- `go vet ./...` for standalone `internal/trafficguardast` using Go 1.23.2.
- `gofmt` check for all Go files in the integration payload.
- `go test` of the isolated AST-analysis fact collection package using a temporary Store compile stub. The SQLite-backed integration test was excluded because the SQLite Go driver is not cached in this environment.
- `go vet` of isolated AST parser, analysis, and migration packages using the temporary Store compile stub.
- Migration 10 table DDL executed with Python SQLite; all three expected tables were created.
- `bash -n apply-integration.sh`.
- Apply script executed successfully against disposable mock repositories representing both the original overlay README and the README currently committed to GitHub. It restored the nested module path/dependencies, upgraded the Go directive, replaced both Docker base images, wired the worker and migration, and installed the CI workflow.
- ZIP integrity and SHA256 verification.

## Not run here

- Full application `go test ./...` and `go vet ./...` under Go 1.27.4.
- Full Go integration test using `modernc.org/sqlite`.
- Docker image build.
- GitHub Actions run.

Reasons: this runtime has Go 1.23.2, the project dependencies are not cached, outbound network/DNS is unavailable, and Docker is not installed. Go 1.27.4 is an official release, but its toolchain archive could not be downloaded in this runtime.

## Remote GitHub status

The repository currently has no `.github/workflows/ci.yml` on `main`. The integration kit adds one, which will automatically run on pushes to `main` and `integrate/**`, and on pull requests. Creating the branch was attempted twice; GitHub returned HTTP 403 `Resource not accessible by integration`. No remote branch, commit, PR, or change to `main` was created.
