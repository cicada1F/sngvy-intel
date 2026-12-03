# DOCKER_SPEC — isolated deployment

Redis, API, dispatcher, each worker class, scheduler, Prometheus and optional Telegram run as separate Compose services. Private bridge network; only API and Prometheus are host-bound to loopback by default. Redis has no published port. Mount SQLite, Redis AOF, backups and staging on named volumes. Config is read-only. Secrets come from `.env`/secret files and never enter images.

Every service has restart policy, health check where meaningful, explicit CPU/memory limits, non-root user, read-only root filesystem where compatible, dropped Linux capabilities, `no-new-privileges`, bounded logs and stop grace period. Pin image versions/digests for release. Do not use Compose `deploy.replicas` as a substitute for an orchestrator; scale workers explicitly after resource tests.

Startup: Redis healthy -> API and dispatcher; workers can start independently and reconnect with backoff; scheduler waits for durable storage; Telegram starts only when enabled and allowlists are non-empty. A Redis outage must not prevent API health or durable job acceptance while outbox capacity remains. No host Docker socket mount.
