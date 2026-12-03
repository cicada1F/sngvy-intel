# INTEGRATIONS_SPEC

## CrowdSec

Separate per-node LAPI clients with explicit node identity and credentials. Read-only status/decisions by default. Mutations disabled unless `allow_mutations` is explicitly enabled for a node and policy. Use LAPI decision APIs; never mutate firewall directly. Hub catalogue is global metadata; installed assets are tracked per node and must not be conflated with catalogue availability. Publish only local staging artifacts.

## Maltrail

Treat Maltrail events as external observations, not repository-derived IOC. Preserve sensor, event time, signature, source/destination, direction only when explicit, severity and raw-event hash. Cursor by file identity/offset; handle rotation and truncation. Deduplicate without losing sensor provenance. No automatic ban.

## RemnaAdmin / Remnawave

Read-only integration by default. The account-level torrent enforcement path is the deployed RemnaAdmin Node Agent correlating per-node nDPI with Xray access logs and submitting attributed events to RemnaAdmin. Central packet mirroring alone does not establish VPN account identity. sngvy-intel monitors nodes/violations/status and must not duplicate or bypass RemnaAdmin's enforcement logic. No user-disable API calls in this project unless separately specified and approved.

## NetBird

Treat the existing private NetBird connectivity as transport, not as authentication. Use TLS/API credentials and narrow ACLs even on the overlay. No automatic peer/network configuration changes.
