# TELEGRAM_SPEC — unified operations control plane

One long-polling gateway; no worker polls Telegram. Gateway validates update, user ID, chat ID, role, rate limit and action policy, writes audit/action request, then submits durable job through outbox. Long operations always execute in workers.

## Menu

Dashboard; CrowdSec; GitHub; Intelligence; Infrastructure; Jobs/DLQ; Notifications; Backups; Settings. Every screen has pagination, refresh and a return path. Commands remain available for operational fallback.

## RBAC

`owner`, `administrator`, `operator`, `viewer`. Default deny. Viewer is read-only. Operator may request repository sync and low-risk scoped actions. Administrator may approve configured operational actions. Owner manages users/roles and policy. Numeric Telegram user and chat allowlists are mandatory; usernames are not identity.

## Callback protocol

`callback_data` contains only a short opaque random token. Store only token hash, bound to user ID, chat ID, message ID, action, canonical parameters, expiry and consumed state. Atomically consume once. Never trust parameters echoed by Telegram. Reject replay, expired, wrong-user/chat/message and role-changed tokens.

## CrowdSec actions

Read status and decisions from explicitly configured LAPI nodes. Unban preview queries actual decisions and returns exact matched decision IDs; CIDR size is not assumed to equal number of decisions. Confirmation removes only those IDs. Ban/unban mutations disabled by default and require node-specific explicit opt-in, allowlist/trusted-range checks and audit. Broad IPv4 ranges `/16` or wider and IPv6 `/64` or wider require exact CIDR re-entry and second administrator approval. No firewall flush, shell commands or direct ipset manipulation.

## Notifications

Critical events immediate; normal events grouped per category/server/time window; daily digest; quiet hours apply only to noncritical events. Deduplicate storms and include a linkable job/event ID. Delivery failures are retried through durable notification outbox.

## Additional functions

Repository force sync, job status, DLQ inspect/retry, indicator lookup/provenance, Hub catalogue diff, staging report, worker/Redis/SQLite health, backup run/verify, notification preferences, maintenance mode and diagnostic bundle. Service restarts require high-privilege role and explicit confirmation; no generic restart-all button.
