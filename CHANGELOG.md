# Changelog

## 0.1.9 — ingestion and AST integrity hardening

- Moved all current-head GitHub file downloads outside the SQLite write
  transaction, while preserving transactional snapshot persistence.
- Added Git object SHA-1 verification for current-head and historical downloads.
- Added SHA-1, raw-size, and SHA-256 verification when reusing cached historical
  blobs.
- Made repository manifest decoding strict and added validation for YAML
  document count, unknown fields, identifiers, upstream references, glob
  syntax, and output declarations.
- Bumped the TrafficGuard AST analyzer identity to `trafficguard-go-ast-v2`.
- Added immutable Git object and SHA-256 checks to AST blob reads.
- Suppressed confirmed AST deltas for files with incomplete parser results while
  retaining parser diagnostics and partial facts for review.
- Tightened command execution recognition for direct, shell, `env`, and `sudo`
  forms and added false-positive regression coverage.
- Replaced the mutating `scripts/check.sh` behavior with a non-mutating format,
  test, and vet gate.
- Archived the 0.1.8 integration kit and duplicate project snapshots under
  `.history/0.1.8/` so the active source tree has one unambiguous build root.

## 0.1.8-dev — TrafficGuard AST integration candidate

- Added the Go AST stage, SQLite migration 10, worker integration, parser
  diagnostics, and pinned-blob comparison. This candidate's original apply
  scripts and payload are preserved in `.history/0.1.8/`.
