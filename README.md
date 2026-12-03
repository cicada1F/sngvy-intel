# sngvy-intel — TrafficGuard Go AST overlay

**Status:** development overlay for the missing `0.1.7-dev` source tree. This is not a full `sngvy-intel` release and is not wired into the application's SQLite schema, workers, API, or CrowdSec staging pipeline.

## What is included

`internal/trafficguardast` is a dependency-free Go package that parses one Go source file and returns deterministic structural observations:

- package/import metadata and a SHA-256 of the exact source bytes;
- function and method symbols, including receiver and source line range;
- call-site records with caller, callee, line/column and normalized source expression;
- a lexical call graph (call expression edges, not proven runtime reachability);
- candidate evidence for `iptables`, `ip6tables`, `ipset`, `systemctl`, selected `exec.Command`/`exec.CommandContext` patterns, destructive firewall tokens and selected HTTP request calls;
- parser diagnostics, including when Go can return a partial syntax tree;
- deterministic path-local `Compare` output for symbols and classified call sites.

## Test

Requires Go 1.23 or newer. No third-party modules are used.

```bash
GOTOOLCHAIN=local GOPROXY=off go test ./...
GOTOOLCHAIN=local GOPROXY=off go vet ./...
```

## API sketch

```go
result := trafficguardast.Analyze("internal/firewall/apply.go", sourceBytes)

// Analyze the matching path in both pinned snapshots, then compare those facts.
deltas := trafficguardast.Compare(upstreamResult, forkResult)
```

`Compare` is path-local. The caller must pair files using the repository comparison records and preserve upstream/fork repository IDs, pinned commit SHAs, source path, blob hashes and analyzer version in durable storage. Do not compare files with different paths unless the caller deliberately models a rename.

## Integration plan for the main application

1. Restore the exact `sngvy-intel-0.1.7-dev` source tree.
2. Copy `internal/trafficguardast` into the main module (or move the package under `internal/analysis`).
3. Add append-only migration tables for AST symbols, call sites and parse diagnostics. Use uniqueness keys that include upstream/fork repo IDs, both pinned commit SHAs, path, source content SHA-256, analyzer version, fact kind and stable fact identity.
4. Read immutable Git blob snapshots already referenced by `repository_comparisons`; never refetch mutable branch heads during analysis.
5. Parse only `.go` implementation files. Persist parse diagnostics and continue other files; do not mark a partial parse as a complete clean result.
6. Compare matching path snapshots and retain `shared`, `added_in_fork`, and `missing_in_fork` facts. Preserve both source histories independently.
7. Add worker idempotency around the pinned comparison pair and analyzer version; keep the analysis queue separate from GitHub synchronization.
8. Add integration tests against the real `repository_comparisons` schema and migrations before calling this integrated.

## Important limits

This is **AST-level static evidence**, not a semantic or security analyzer. It does not resolve Go types, aliases, interfaces, reflection, generated code, build tags, platform-specific compilation, interprocedural data flow, command wrappers comprehensively, or runtime reachability. Some classifications intentionally use string-literal heuristics and can produce false positives or miss indirect behavior. `http.Client.Do(req)` is not sufficient by itself to prove that a request downloads a network list. A call graph edge only proves that a call expression appears syntactically inside a function body; it does not prove that the function is reachable or that the call executes.

Never translate these facts directly into maliciousness, vulnerability, firewall policy, automatic bans, or production changes. Human review and additional analysis are required.
