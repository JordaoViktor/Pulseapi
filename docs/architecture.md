# PulseAPI Architecture

## Overview

PulseAPI is one Go module with two long-running entrypoints (`cmd/api`, `cmd/worker`) and two one-shot/tool entrypoints (`cmd/migrate`, `cmd/demo-targets`), plus a Next.js App Router frontend.

- **API (`cmd/api`)** — Gin REST API, session auth, public status endpoint, WebSocket hub, Prometheus `/metrics`, health endpoints, Redis cache for aggregates. It never performs probes.
- **Worker (`cmd/worker`)** — scheduler, bounded probe worker pool, Redis Streams consumer mode or PostgreSQL claim polling, outbox dispatcher, notification delivery loop, lease recovery, retention cleanup, and its own internal metrics/health server.
- **Migrations (`cmd/migrate`)** — goose SQL migrations embedded in the binary and an idempotent `seed-demo` command.
- **Web (`apps/web`)** — Next.js dashboard and public status page using TanStack Query, Recharts and shadcn-style Radix components.

PostgreSQL is the source of truth for monitors, checks, incidents, notification work and public status configuration. Redis is a rebuildable accelerator: Streams for job dispatch, short-TTL aggregate cache, and Pub/Sub for realtime events. When `QUEUE_DRIVER=postgres`, Redis is not required at all; realtime then uses PostgreSQL `LISTEN/NOTIFY`.

## Request and check lifecycle

1. `POST /api/v1/monitors` validates the URL through the SSRF policy and stores the canonical URL, cadence, timeout, expected status range, thresholds, TLS warning days and channel bindings. New/resumed monitors are due immediately.
2. The scheduler ticks every `SCHEDULER_TICK` (default 1s). In one transaction it selects due enabled monitors with `FOR UPDATE SKIP LOCKED`, advances `next_check_at`, and inserts durable `check_jobs` rows with a partial unique index on `(monitor_id, config_version, scheduled_at)` for scheduled work. Overdue monitors are coalesced: the next check is scheduled one interval from now instead of generating catch-up bursts; missed slots show up as coverage gaps rather than fabricated results.
3. In Redis mode the worker publishes new pending job IDs to a Redis Stream and marks `dispatched_at`; the reconciliation loop re-dispatches pending jobs whose dispatch marker is missing or stale (Redis loss/restart) and consumers run `XAUTOCLAIM` to recover abandoned pending entries. In PostgreSQL mode, workers poll `check_jobs` directly.
4. A worker claims a job by atomically incrementing `attempts`, setting `state='running'`, a fencing `lease_token`, `lease_owner`, and `lease_expires_at`. A partial unique index guarantees at most one running job per monitor across all replicas. A duplicate Redis delivery cannot execute a job concurrently: the DB lease/fencing check is authoritative.
5. The probe runs outside the transaction with a per-request context deadline and a fresh SSRF-safe transport. Target timeouts/HTTP failures are valid results, not job retries.
6. Completion opens a transaction, re-checks the job's lease token and the monitor's `config_version`, inserts the result with `ON CONFLICT (job_id) DO NOTHING` for idempotency, applies incident/streak policy, and inserts outbox events — all atomically. Paused, deleted, or superseded jobs become `stale` and cannot overwrite newer state. Manual checks are persisted but do not alter scheduled streak/incident state.
7. Expired running leases are recovered by a periodic loop: jobs with remaining attempts return to `pending`; exhausted jobs become `dead` with a sanitized error. A repeated result insert or completion is a no-op.

## Monitor state and incident policy

States: `pending`, `operational`, `degraded`, `down`, `paused`.

- A failed scheduled check below the failure threshold moves the monitor to `degraded`. Reaching `failure_threshold` opens one incident (`incidents` partial unique index for `resolved_at IS NULL`) and sets state `down`.
- While an incident is open, further failures update `last_failure_at` without opening another incident or outbox event. Consecutive successes must reach `recovery_threshold`; the incident then resolves with reason `recovered` and state becomes `operational`.
- **Pause** disables scheduling, cancels pending jobs, resets streaks and resolves any open incident with administrative reason `paused` (emitting `incident.resolved`). **Resume** enables scheduling, resets streaks, sets `pending` and makes the monitor due immediately.
- **Major configuration changes** (URL, method, interval, timeout, expected status range, redirects) increment `config_version`, reset streaks, supersede pending old-version jobs and schedule an immediate check; in-flight old-version results become `stale`. Threshold/TLS/name changes are not major.
- **Delete monitor** permanently cascades check jobs, results, incidents and channel bindings. It is documented as explicit destruction of that monitor's history (no recovery alert for deletion).
- Internal probe processing errors (`internal`) are retried via `FailJobRetry` with bounded exponential backoff and jitter; terminal failures become `dead` and are not counted as target downtime.

## Metric semantics

- **Availability** = successful completed scheduled probes / (successful + failed completed scheduled probes) in the selected window. If no scheduled probe completed, availability is `null` and `no_data=true`; UI renders `N/A`. Manual checks are excluded from scheduled aggregates (`manual_excluded=true`).
- **Coverage** compares expected scheduled checks (window bounded by monitor creation and its configured interval) against completed scheduled results; missed slots are reported, never invented.
- **Latency** is elapsed wall time from request start to response header receipt measured with Go's monotonic clock (`time.Since`), including DNS resolution, TCP connect, TLS handshake and request/header time as applicable. Response bodies are not read beyond a tiny 512-byte drain/close. `httptrace` optionally records DNS/connect/TLS/TTFB stage timings, handling connection reuse/unavailable stages as null.
- **Percentiles** p50/p95 are exact nearest-rank over successful probe latencies in the bounded raw window; global percentiles are computed from raw samples, never by averaging per-monitor percentiles. Mean is reported separately. Failures are reported separately with bounded error categories: `dns`, `timeout`, `network`, `tls`, `unexpected_status`, `rejected_target`, `internal`.
- **TLS**: certificate `NotAfter` is recorded on HTTPS responses (`tls_not_after`). A `tls.expiring` outbox event is emitted once when within `tls_warn_days`; reminders dedupe per `(monitor, certificate NotAfter, threshold)` and reset when the certificate changes.

## Persistence model

Tables (see `apps/backend/migrations/00001_init.sql`):

- `users`, `sessions` — single-owner Argon2id account and hashed opaque session tokens with expiry/revocation.
- `monitors` — config, state, streaks, `config_version`, `next_check_at`, TLS warning state, timestamps. Indexes on due enabled monitors and state.
- `check_jobs` — durable work with source (`scheduled`/`manual`), attempts, lease fencing fields, dispatch marker, traceparent. Unique scheduled slot, one running job per monitor, due/lease indexes.
- `check_results` — one result per job (unique), source, timestamps, latency, nullable HTTP status, success, error code, TLS expiry, optional stage timings.
- `incidents` — open/resolved timestamps, sanitized reason categories, partial unique open incident per monitor.
- `notification_channels`, `monitor_channels` — AES-GCM encrypted config/nonce, key version, enabled flag and bindings.
- `outbox_events` — deduped (`dedupe_key`) events with leasing/retry state.
- `notification_deliveries` — one delivery per `(dedupe_key, channel_id)` with status, attempts, safe last error, next attempt, sent time.
- `public_status_pages`, `public_status_monitors` — opt-in slug, enabled flag, explicit monitor selection and safe labels.

Retention cleanup runs hourly: check results older than `CHECK_RETENTION_DAYS`, resolved incidents older than `INCIDENT_RETENTION_DAYS` (skipping pending deliveries/outbox references), eligible completed/cancelled jobs without results, old deliveries/outbox rows and stale sessions. History beyond retention is permanently lost.

## Async processing, cache and realtime

- **Outbox dispatcher** claims events with leases, resolves target channels (enabled channels bound to the incident/TLS monitor, or the single channel for test events), inserts deduped deliveries, then marks the event done. Crash/retry is idempotent because delivery uniqueness absorbs replays. Unknown event types/channel config errors become terminal delivery failures.
- **Delivery loop** claims due pending deliveries by bumping attempts and leasing `next_attempt_at`, decrypts config, renders a safe message, sends through SMTP or allowlisted HTTPS webhooks, and records `sent`, `pending` (retry with exponential backoff and bounded Retry-After), `failed` (permanent 4xx/config) or `dead` (5 attempts exhausted). Delivery is at-least-once; external providers may see a duplicate if the process crashes after send but before persistence.
- **Cache** stores aggregate responses for 15-60s (default 30s) keyed by monitor/window/config version; worker invalidation deletes monitor metric keys and overview keys on new results; API mutations invalidate affected keys. Cache failures fall back to PostgreSQL and never cache secrets/session data.
- **Realtime** events are published post-commit to Redis Pub/Sub (Redis mode) or PostgreSQL `NOTIFY` (Postgres mode). The API hub authenticates upgrades, enforces Origin, caps message sizes/connection buffers and disconnects slow clients. Events: `monitor.check.completed`, `incident.opened`, `incident.resolved`, `monitor.updated`, `notification.updated`. Pub/Sub/NOTIFY may drop events; clients reconnect with exponential backoff and invalidate TanStack Query keys, and polling every 10 seconds is the disconnected fallback (15s on the public status page).

## Observability

- Prometheus metrics: `pulseapi_checks_total{outcome,error_category}`, `pulseapi_check_duration_seconds` histogram, `pulseapi_jobs_queued`, `pulseapi_workers_active`, `pulseapi_scheduler_lag_seconds` histogram (seconds between a monitor's due time and the claiming scheduler tick), `pulseapi_job_retries_total`, `pulseapi_notification_attempts_total{channel,outcome}`, `pulseapi_incident_transitions_total{transition}`, HTTP request count/duration by route template/method/status class, `pulseapi_ws_connections`, `pulseapi_dependency_errors_total{component}`, `pulseapi_queue_degraded`, and Go runtime/process collectors. Labels are bounded and never include URLs, monitor IDs, user IDs or raw errors.
- Traces: Gin middleware and key worker operations (scheduler claim, probe, notification delivery) create OpenTelemetry spans; the W3C `traceparent` is stored on jobs and propagated between API and worker. Export is OTLP gRPC to the Collector → Jaeger; an empty endpoint keeps the no-op provider. Observability failures never block checks.
- Logs: JSON `slog` entries include request ID, trace ID and user ID on API requests; query strings, cookies, credentials and webhook URLs are never logged. Health: `/health/live` is process-only; `/health/ready` pings PostgreSQL and Redis (when queue mode requires it) with a 2s timeout.

## Local infrastructure

`compose.yaml` provides `web`, `api`, `worker`, `migrate`, `postgres`, `redis`, `prometheus`, `grafana`, `otel-collector`, `jaeger`, `mailpit`, and the opt-in `demo-targets` profile. Published ports are bound to `127.0.0.1`; PostgreSQL/Redis/OTLP/Mailpit SMTP stay on internal networks. Multi-stage Dockerfiles run as non-root. The demo targets are synthetic and isolated on a dedicated Compose network; the allowlist exists only for explicit dev `host:port` entries and is rejected in production startup.

## Decisions

- [0001 — Modular Go processes and PostgreSQL as source of truth](decisions/0001-modular-go-postgres-source-of-truth.md)
- [0002 — SSRF-safe probing design](decisions/0002-ssrf-safe-prober.md)
- [0003 — At-least-once notifications with transactional outbox](decisions/0003-at-least-once-notifications.md)
