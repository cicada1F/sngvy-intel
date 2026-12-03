# Changelog — AST overlay

## 0.1.8-dev (overlay; not an integrated application release)

- Added a standard-library Go AST parser for TrafficGuard source files.
- Added function/method symbol extraction, call-site observations and lexical call graph edges.
- Added candidate evidence for firewall tools, systemd, selected command execution patterns, destructive firewall command tokens and selected HTTP request calls.
- Added parser diagnostics and deterministic path-local upstream/fork fact comparison.
- Added tests for method receivers, command execution, shell-wrapped firewall commands, ip6tables, ipset, systemd, HTTP calls, parser errors and deterministic comparison.
- No database migrations or application worker/API integration are included because the exact 0.1.7 source tree was not available in the active workspace.
