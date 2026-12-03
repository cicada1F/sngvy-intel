#!/usr/bin/env bash
set -euo pipefail
ROOT="$(git rev-parse --show-toplevel 2>/dev/null || pwd)"
PAYLOAD="$(cd "$(dirname "${BASH_SOURCE[0]}")/.payload" && pwd)"
cd "$ROOT"
[[ -f go.mod && -f internal/store/store.go && -f internal/worker/worker.go ]] || { echo "ERROR: run from sngvy-intel repository root." >&2; exit 1; }
grep -q '^module sngvy-intel-ast-overlay$' go.mod || { echo "ERROR: unexpected root go.mod; refusing to overwrite." >&2; exit 1; }
[[ -f sngvy-intel/go.mod ]] || { echo "ERROR: preserved nested source snapshot is missing." >&2; exit 1; }
grep -q '^module git.cherryon.art/cherrygit/sngvy-intel$' sngvy-intel/go.mod || { echo "ERROR: nested go.mod module path mismatch." >&2; exit 1; }
python3 - <<'PY_PREFLIGHT'
from pathlib import Path
store = Path("internal/store/store.go").read_text()
worker = Path("internal/worker/worker.go").read_text()
readme = Path("README.md").read_text()
dockerfile = Path("Dockerfile").read_text()
if "VALUES(9,?)" not in store or "return err" not in store:
    raise SystemExit("ERROR: migration-9 anchor not found; no files changed.")
if "AnalyzeTrafficGuardComparison(ctx, h.Store.DB)" not in worker:
    raise SystemExit("ERROR: TrafficGuard worker anchor not found; no files changed.")
if not readme.strip():
    raise SystemExit("ERROR: README.md is empty; no files changed.")
if "FROM golang:1.23-alpine AS build" not in dockerfile:
    raise SystemExit("ERROR: expected Go 1.23 Docker builder anchor not found; no files changed.")
if "FROM alpine:3.21" not in dockerfile:
    raise SystemExit("ERROR: expected Alpine 3.21 runtime anchor not found; no files changed.")
PY_PREFLIGHT
BACKUP="${TMPDIR:-/tmp}/sngvy-intel-pre-ast-integration-$(date -u +%Y%m%dT%H%M%SZ)"
mkdir -p "$BACKUP"
cp go.mod Dockerfile internal/store/store.go internal/worker/worker.go VERSION README.md "$BACKUP/"
for path in internal/analysis/trafficguard_ast.go internal/analysis/trafficguard_ast_test.go internal/store/trafficguard_ast.go internal/store/trafficguard_ast_test.go internal/trafficguardast/analyzer.go internal/trafficguardast/analyzer_test.go docs/TRAFFICGUARD_AST.md .github/workflows/ci.yml; do
  if [[ -f "$path" ]]; then mkdir -p "$BACKUP/$(dirname "$path")"; cp "$path" "$BACKUP/$path"; fi
done
echo "Backups: $BACKUP"
cp sngvy-intel/go.mod go.mod
sed -i 's/^go 1\.23\.0$/go 1.27.4/' go.mod
cp "$PAYLOAD/Dockerfile" Dockerfile
mkdir -p internal/analysis internal/store internal/trafficguardast docs .github/workflows
cp "$PAYLOAD/internal/analysis/trafficguard_ast.go" internal/analysis/
cp "$PAYLOAD/internal/analysis/trafficguard_ast_test.go" internal/analysis/
cp "$PAYLOAD/internal/store/trafficguard_ast.go" internal/store/
cp "$PAYLOAD/internal/store/trafficguard_ast_test.go" internal/store/
cp "$PAYLOAD/internal/trafficguardast/"*.go internal/trafficguardast/
cp "$PAYLOAD/docs/TRAFFICGUARD_AST.md" docs/
cp "$PAYLOAD/.github/workflows/ci.yml" .github/workflows/
python3 - <<'PY'
from pathlib import Path
store = Path("internal/store/store.go")
s = store.read_text()
old = '''\t_, err = s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version,applied_at) VALUES(9,?)`, time.Now().UTC().Format(time.RFC3339Nano))
\treturn err
}'''
new = '''\t_, err = s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version,applied_at) VALUES(9,?)`, time.Now().UTC().Format(time.RFC3339Nano))
\tif err != nil { return err }
\tif err := s.migrateTrafficGuardAST(ctx); err != nil { return fmt.Errorf("migration 10: %w", err) }
\treturn nil
}'''
if old not in s: raise SystemExit("ERROR: migration-9 anchor not found")
store.write_text(s.replace(old, new, 1))
worker = Path("internal/worker/worker.go")
s = worker.read_text()
old = '''\tif manifest.Name == "traffic-guard" {
\t\tif _, err := analysis.AnalyzeTrafficGuardComparison(ctx, h.Store.DB); err != nil {
\t\t\treturn fmt.Errorf("analyze traffic-guard upstream/fork differences: %w", err)
\t\t}
\t}
\treturn nil'''
new = '''\tif manifest.Name == "traffic-guard" {
\t\tif _, err := analysis.AnalyzeTrafficGuardComparison(ctx, h.Store.DB); err != nil {
\t\t\treturn fmt.Errorf("analyze traffic-guard upstream/fork differences: %w", err)
\t\t}
\t\tif _, err := analysis.AnalyzeTrafficGuardASTComparison(ctx, h.Store.DB); err != nil {
\t\t\treturn fmt.Errorf("analyze traffic-guard Go AST differences: %w", err)
\t\t}
\t}
\treturn nil'''
if old not in s: raise SystemExit("ERROR: TrafficGuard worker anchor not found")
worker.write_text(s.replace(old, new, 1))
readme = Path("README.md")
s = readme.read_text()
old_status = "**Status:** development overlay for the missing `0.1.7-dev` source tree. This is not a full `sngvy-intel` release and is not wired into the application's SQLite schema, workers, API, or CrowdSec staging pipeline."
new_status = "**Status:** `0.1.8-dev` development integration candidate. The TrafficGuard Go AST stage is wired into the analysis worker and SQLite migration 10. This remains a development build; it is not production-ready and does not trigger enforcement actions."
if old_status in s:
    s = s.replace(old_status, new_status, 1)
s = s.replace("gofmt -w ./cmd ./internal", "gofmt -w $(find cmd internal -type f -name \"*.go\")")
section = "## Integrated TrafficGuard AST stage"
if section not in s:
    s += "\n\n## Integrated TrafficGuard AST stage\n\nSee `docs/TRAFFICGUARD_AST.md` for the data model, pinned-blob behavior, migration 10, idempotency, and analysis limits. The existing lexical analyzer remains enabled; AST observations are an additional layer.\n"
readme.write_text(s)
Path("VERSION").write_text("0.1.8-dev-integration-candidate\n")
PY
gofmt -w internal/store/store.go internal/worker/worker.go internal/store/trafficguard_ast.go internal/store/trafficguard_ast_test.go internal/analysis/trafficguard_ast.go internal/analysis/trafficguard_ast_test.go internal/trafficguardast/*.go
echo "Integration files applied. Next run: go mod download && go test ./... && go vet ./..."
