# TrafficGuard Go AST analysis (0.1.9)

The AST stage is an additional static-analysis layer. It does not replace the
existing lexical capability comparison and does not produce a maliciousness,
vulnerability, or enforcement verdict.

## Data flow

1. GitHub synchronization pins upstream and fork commit SHAs and stores immutable
   file observations and Git blobs in SQLite.
2. The analysis worker runs the existing lexical comparison and then the AST
   comparison for `traffic-guard`.
3. The AST stage reads only `.go` paths and only blob SHAs already recorded in
   `repository_comparisons`. It never fetches a mutable branch head.
4. Symbols, call sites, call edges, imports, content hashes, parser diagnostics,
   and path-local deltas are persisted in SQLite migration 10. Calls inside
   function literals are attributed to stable line-scoped closure identities.
5. A syntax error is persisted as an incomplete parse. Partial facts remain
   available for investigation, but the row is never marked parse-complete and
   incomplete files do not produce confirmed comparison deltas.

## Tables

- `traffic_guard_ast_files`: one immutable parsed side of a pinned comparison.
- `traffic_guard_ast_facts`: normalized symbol, call, and call-edge observations.
- `traffic_guard_ast_deltas`: shared, fork-only, and upstream-only facts, with
  both parse-completeness flags and source-side JSON evidence.

All uniqueness keys include both repository IDs, both commit SHAs, path, side
where applicable, fact identity, and analyzer version (`trafficguard-go-ast-v2`).
Re-running the same pinned comparison is idempotent. A new analyzer version creates new observations
instead of rewriting previous results.

## Limitations

This is syntax-tree evidence, not type checking, control-flow analysis,
interprocedural dataflow, complete reachability, runtime testing, or a security
verdict. The command classifier uses conservative string-literal and executable-token
heuristics; it is not a shell interpreter. Findings must not be translated directly into CrowdSec rules, firewall changes, bans, or
Remnawave account actions. CrowdSec output remains staging-only.
