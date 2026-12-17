# PulseAPI — Implementation Specification for Claude Code

> **Purpose:** Build a production-minded, self-hosted API uptime and latency monitoring platform for an engineering portfolio. This document is the implementation brief, not a claim that the application already exists.
>
> **Product:** PulseAPI · **License:** MIT · **Default cost:** zero in infrastructure fees when running locally with Docker Compose and open-source tools.

## 1. Instructions for Claude Code

Act as a senior backend, frontend, platform and security engineer. Implement the application in the current repository, incrementally, with working code and tests. Do not stop at scaffolding or architecture diagrams.

- Inspect the existing repository, Git status and instructions before editing. Preserve unrelated files and user changes. If the repository is empty, initialize the monorepo described below.
- Use current stable, mutually compatible dependency versions, verify them against official documentation and pin them in lockfiles, Go modules and container image tags. Do not invent package APIs or use floating `latest` tags for reproducible builds.
- Prefer boring, maintainable solutions. Start with a modular Go backend and worker process, not a fleet of microservices. Keep API contracts independent of storage and frontend internals.
- Work through the milestones in order. At each milestone run formatting, linting, tests and relevant integration checks. Fix failures rather than deleting or weakening tests. Do not say a test passed unless it ran successfully.
- Do not add paid services, provision cloud infrastructure, register external accounts, commit secrets, push to GitHub or perform destructive commands without explicit approval. Use synthetic data and local mocks for development.
- If a dependency, environment or permission prevents a step, document the exact blocker and implement independent work. Keep `docs/implementation-status.md` accurate, with completed items, commands run, results and remaining work.
- Deliver a working repository, public-facing `README.md`, an architecture document, API contract, migrations, CI workflow, reproducible demo and screenshots captured from the actual running UI. This specification can be kept as `docs/IMPLEMENTATION.md`.
- Write source code, comments, API names, UI copy, commit suggestions and public documentation in English. Prefer meaningful naming, explicit error handling and small testable units.

## 2. Product vision and scope

PulseAPI is a lightweight alternative to UptimeRobot and Better Stack, with selected observability concepts from Datadog. A user registers an HTTP(S) endpoint and configures a check interval, timeout, expected status and incident policy. Background workers check it periodically, record results, detect outages and show trends in a dashboard. Notifications are sent on incident opening and recovery, not for every failed check.

**PulseAPI vs. GoBench:** GoBench is a controlled performance/load-testing tool; PulseAPI continuously performs low-volume synthetic availability checks. It actively sends small, scheduled probes; it is not passive production traffic monitoring. Do not implement load generation in PulseAPI.

### User stories

- As a developer, I can create, edit, pause, resume and delete monitors without restarting the system.
- As an operator, I can inspect response latency, uptime, error categories and incident history over selectable time windows.
- As an operator, I can receive deduplicated alerts and see delivery attempts and failures.
- As a project owner, I can optionally publish a status page exposing only selected services and sanitized incident summaries.
- As a platform engineer, I can observe PulseAPI itself using Prometheus, Grafana and OpenTelemetry.

### Scope boundaries

Implement all core technologies below through milestone 6. A single-region self-hosted deployment is the initial scope. Multi-region probes, billing, full SSO, complex RBAC, scripted/browser checks and managed cloud deployment are future extensions, not prerequisites. Initial authentication is single-owner/local deployment; never describe this as a secure multi-tenant SaaS unless tenant isolation is separately implemented and tested.

## 3. Technology stack (required)

| Layer | Technology | Purpose |
|---|---|---|
| Backend | Go, Gin | REST API and HTTP server |
| Concurrency | goroutines, channels, context, sync | bounded worker pools, deadlines, cancellation, graceful shutdown |
| HTTP probing | Go `net/http`, `net`, `crypto/tls` | requests, DNS, timing, TLS certificate inspection |
| Persistence | PostgreSQL, pgx, SQL migrations (goose or golang-migrate) | monitors, check history, incidents, notification outbox and durable jobs |
| Cache and async processing | Redis, go-redis, Redis Streams consumer groups | short-lived aggregate cache, job dispatch and realtime event distribution |
| Frontend | Next.js (App Router), React, TypeScript | responsive dashboard and public status page |
| UI and data fetching | Tailwind CSS, shadcn/ui, TanStack Query, Recharts | accessible components, server-state cache, visualizations |
| Realtime | WebSockets (maintained Go library, e.g. coder/websocket) | incremental monitor/incident updates |
| Metrics | Prometheus, Go client | system metrics and operational alerts |
| Visualization | Grafana | provisioned operational dashboards |
| Tracing | OpenTelemetry SDK, OTLP Collector, Jaeger | cross-process traces for API, jobs, probes and alerts |
| Local infrastructure | Docker, Docker Compose | reproducible services and networks |
| Backend tests | Go `testing`, `httptest`, race detector, Testcontainers for Go | unit, integration, concurrency and security tests |
| Frontend tests | Vitest, React Testing Library, Playwright | unit/component and end-to-end tests |
| Quality and CI/CD | gofmt, go vet, golangci-lint, ESLint, TypeScript, GitHub Actions | consistent style and continuous integration |
| Local email | Mailpit | free SMTP capture and test UI |
| Alert integrations | SMTP, Slack incoming webhooks, Discord webhooks | optional external notification channels, mocked locally |

Redis and observability are introduced after the durable PostgreSQL-backed baseline works; they are required in the complete portfolio version. Jaeger, Mailpit, Testcontainers, UI libraries and migrations tooling are implementation additions chosen to make the original stack practical.

## 4. Architecture

```mermaid
flowchart TB
    UI[Next.js dashboard / status page] -->|REST and WebSocket| API[Gin API]
    API --> DB[(PostgreSQL)]
    API --> RC[(Redis)]
    S[Go scheduler] -->|Claim due monitors and persist jobs| DB
    S -->|Dispatch durable job IDs| RC
    RC --> W[Go worker pool]
    W -->|Safe HTTP probes| T[Monitored endpoints]
    W -->|Transactional results and incidents| DB
    DB --> O[Outbox dispatcher]
    O --> RC
    RC --> API
    O --> N[Notification delivery workers]
    N --> M[Mailpit or configured SMTP]
    N --> X[Slack or Discord]
    API --> P[Prometheus]
    S --> P
    W --> P
    N --> P
    P --> G[Grafana]
    API --> C[OTel Collector]
    S --> C
    W --> C
    N --> C
    C --> J[Jaeger]
```

Use one Go codebase with separate entrypoints for API and worker. The worker can run scheduler, probe consumers and notification dispatcher in one process initially; split roles with configuration if useful. PostgreSQL is the source of truth; Redis is a rebuildable accelerator, never the sole copy of a check, incident or notification job. The browser never accesses PostgreSQL or Redis directly. Prefer a same-origin reverse proxy or ingress for API and WebSocket paths in a deployment; local dev may use explicitly allowlisted origins.

### Suggested repository layout

```text
pulseapi/
  apps/
    backend/
      cmd/api/main.go
      cmd/worker/main.go
      internal/
        config/           # validated environment configuration
        domain/           # Monitor, Check, Incident, policy types
        monitors/         # application services
        scheduler/        # due checks, leasing, recovery
        probe/            # HTTP/TLS, timings, SSRF-safe transport
        incidents/        # transition rules
        notifications/    # outbox, SMTP, Slack, Discord adapters
        realtime/         # WebSocket hub and event distribution
        auth/             # session/auth middleware
        store/postgres/   # queries and transactions
        queue/redis/      # consumer groups and dispatch
        cache/            # aggregate cache
        observability/    # metrics and traces
        httpapi/          # Gin routes, handlers, DTOs, middleware
      migrations/
      tests/integration/
      go.mod
      go.sum
      Dockerfile
    web/
      app/
      components/
      features/
      lib/
      tests/
      e2e/
      package.json
      Dockerfile
  contracts/openapi.yaml
  infra/
    prometheus/
    grafana/provisioning/
    grafana/dashboards/
    otel/collector.yaml
    demo-targets/
  docs/
    architecture.md
    security.md
    implementation-status.md
    decisions/
  .github/workflows/ci.yml
  compose.yaml
  .env.example
  .gitignore
  Makefile
  README.md
  LICENSE
```

Avoid needless interfaces: use them at persistence, clock, probe and notification boundaries when they help testability. Inject a clock for scheduler and incident tests; no sleeps for deterministic unit tests.

## 5. Functional requirements

### Monitor configuration

Each monitor supports a display name, HTTP(S) URL, GET or HEAD, check interval (minimum 30 seconds in the initial product), timeout (default 10 seconds; less than interval), expected HTTP status range (default 200–299), enabled state, optional TLS expiry warning threshold (default 14 days), failure/recovery thresholds (default 3 consecutive failed / 2 consecutive successful checks), and notification-channel bindings. Follow redirects only when explicitly enabled (default off), with a maximum of 3 hops and full validation of every hop. Optional custom headers can be added after core probing, with encrypted-at-rest secrets, redaction and no forwarding of credentials to a different origin. No arbitrary request bodies or methods that mutate targets in the initial release.

### Dashboard and pages

- Overview: monitored endpoints, counts by state, availability, p50/p95 latency, active incidents, recent events. Clearly label time ranges and data coverage.
- Monitors: searchable/filterable list; create/edit form, pause/resume, manual check with cooldown, delete confirmation; recent check timeline.
- Monitor detail: response-time chart, status history, HTTP status/error category, TLS expiry, incident timeline and configuration. Time windows: 1h, 24h, 7d, 30d. Distinguish no data from zero.
- Incidents: open/resolved list, start/end, duration, cause category, affected monitor, notification history.
- Alerts/settings: channel configuration, send test alert, delivery state and last errors (redacted).
- Public status page: opt-in, random or validated slug, explicitly published monitors, display labels and sanitized incidents only. Do not expose target URLs, request headers, private metadata or raw error messages.
- UX: responsive desktop/mobile, light and dark mode, keyboard navigation, accessible chart summaries, loading/empty/error/offline states, and clear timestamps. Use text/icon status indicators as well as color. Do not populate real dashboard views with fake production metrics; demo data must be labeled.

### Check result and metrics semantics

- Availability = successful completed probes / (successful + failed completed probes) for the selected window; show N/A if there are no completed probes. Do not count missed jobs or paused periods as successful. Report expected vs. completed scheduled checks separately (coverage), and exclude manual checks from scheduled uptime by default.
- Latency = elapsed wall time measured using Go's monotonic clock for the configured probe, including network stages and response header receipt; document exactly what is measured. Report p50, p95 and mean for successful probes, and show failures separately. Never average individual percentiles to get a global percentile.
- Use `httptrace` for optional DNS/connect/TLS/TTFB detail, handling connection reuse and unavailable fields correctly. Record a small typed failure reason: DNS, timeout, network, TLS, unexpected status, rejected target, internal error. Internal scheduling errors do not represent target downtime.
- Keep monitor states `pending`, `operational`, `degraded`, `down`, `paused`. One or more failures below threshold may show degraded; open incident at threshold; while incident is open, remain down until recovery threshold; pause suspends checks and resolves any open incident with explicit administrative reason (not recovery). Reset streaks on resume and major configuration changes. Document the policy for deleted monitors and stale results.
- Record `scheduled_at`, `started_at`, `finished_at`, duration, status code (nullable), `success`, source (`scheduled`/`manual`) and sanitized error code. Do not store arbitrary response bodies. Bound any diagnostic reads. Store all timestamps in UTC and render locally in the UI.

## 6. Persistence and migrations

Use UUIDs (application-generated or supported database defaults), `timestamptz`, foreign keys, CHECK constraints and parameterized SQL. Apply migrations through a one-shot Compose service or explicit migration command, not competing process startup migrations. Add indexes for actual access patterns.

| Table | Key fields / invariants |
|---|---|
| `users` | id, email/login, password_hash; initial single-owner bootstrap |
| `sessions` | hashed session token, user_id, expires_at, revoked_at |
| `monitors` | id, name, url, method, interval_seconds, timeout_ms, expected_status_min/max, enabled, next_check_at, config_version, state, streak counters, TLS threshold, timestamps |
| `check_jobs` | id, monitor_id, scheduled_at, source, config_version, state, attempts, lease_owner, lease_token, lease_expires_at, next_attempt_at; unique scheduled slot per monitor/config version; separate unique manual job ID |
| `check_results` | id, job_id UNIQUE, monitor_id, source, scheduled_at, started_at, finished_at, latency_ms, http_status, success, error_code, tls_not_after |
| `incidents` | id, monitor_id, opened_at, resolved_at, opening_reason, resolution_reason, last_failure_at; partial unique index for one open incident per monitor |
| `notification_channels` | id, type, name, encrypted config, enabled |
| `monitor_channels` | monitor_id, channel_id; unique pair |
| `outbox_events` | id, type, payload, dedupe_key UNIQUE, state, attempts, available_at, lease fields, last_error, created_at |
| `notification_deliveries` | id, incident_id, channel_id, event_type, status, attempts, last_error, sent_at; unique event/channel key |
| `public_status_pages` / `public_status_monitors` | slug, title, enabled, explicitly selected monitor IDs and safe labels |

Indexes: `monitors(enabled,next_check_at)` (partial where enabled), `check_jobs(state,next_attempt_at)` and lease expiry, `check_results(monitor_id,scheduled_at DESC)`, `incidents(monitor_id,opened_at DESC)`, outbox due state/available time, session expiry. Make soft-deletion and retention behavior explicit. Default check retention 30 days, incidents 90 days (configurable); use bounded batched cleanup, document the history lost by retention and don't remove jobs with pending side effects. Add hourly aggregate tables only when measurement justifies them; compute exact percentiles on bounded raw windows initially.

## 7. Scheduling, concurrency and reliability

### Baseline (PostgreSQL only)

1. Scheduler ticks every second (configurable), claims a bounded batch of due monitors using `SELECT ... FOR UPDATE SKIP LOCKED` in a transaction, creates durable jobs and advances `next_check_at` based on the configured cadence. Do not perform network requests inside database transactions.
2. Coalesce overdue slots after prolonged downtime; avoid a burst of catch-up traffic. Report missed check coverage; never fabricate results. Apply a small stable jitter if useful.
3. A bounded Go worker pool (default 10 workers) claims ready jobs with expiring leases and fencing tokens. Enforce one active probe per monitor across replicas with a database-backed claim/constraint; an in-process mutex alone is insufficient. Use a per-target host concurrency/rate cap as well.
4. Probe with a context deadline and the security policy in section 10. A target timeout/HTTP failure is a valid result, not a job retry. Retry only infrastructure/transient processing failures with bounded exponential backoff and jitter; record terminal internal failures separately.
5. Persist the result, update monitor/incident state and insert outbox events in one database transaction. Validate current job lease and config version. A repeated job must not create duplicate results or alerts. Old, paused, deleted or superseded checks must not overwrite new state; cancel or record as stale per documented policy. Process incident state in scheduled order (or reject older results) and keep manual checks from altering scheduled failure streaks by default.
6. On shutdown, stop accepting new work, cancel or drain active probes within a grace period, close transports and DB connections, and allow unfinished jobs to become reclaimable. Recover expired leases after crashes. Use `context.Context` consistently.

### Redis Streams phase

- Dispatch persisted job IDs into a Redis Stream using a durable DB dispatch marker/outbox. If publishing succeeds but marking fails, duplicate delivery is expected and safe. Use consumer groups, acknowledge only after committed result or durable terminal/retry state, and reclaim abandoned pending entries with `XAUTOCLAIM` or the supported equivalent.
- Consumers still acquire/check the authoritative DB lease and fencing token; Redis delivery does not grant exclusive execution. Include a DB reconciliation loop to re-dispatch due, uncompleted jobs after Redis loss, restart or queue inconsistency.
- Bound pending backlog and stream retention; do not trim unacknowledged work without a recovery path. Use appropriate retry and dead-letter handling for malformed events/infrastructure failures, not for normal endpoint downtime. Avoid uncontrolled goroutine creation.
- Cache aggregate responses by monitor/window/config version with a short TTL (e.g. 15–60 seconds); invalidate or refresh on new results. Cache failure falls back to PostgreSQL. Never cache secrets or session data in a public/shared cache.
- Publish post-commit realtime events via Redis Pub/Sub or an explicit realtime stream, with sequence/version IDs. Pub/Sub may lose events; clients resynchronize via REST. When Redis is down, mark queue degradation, retain durable jobs and recover automatically; do not lose state or claim uptime data that wasn't collected.

## 8. REST and realtime contracts

Document in `contracts/openapi.yaml` (OpenAPI 3.x), validate in CI, and use typed DTOs or generated TypeScript types. Prefix REST resources `/api/v1`. Return stable JSON error objects with `code`, `message`, `request_id` and optional safe field errors. Use 400/422 validation, 401 unauthenticated, 403 forbidden, 404 not found, 409 conflict and 429 rate limit consistently; 5xx errors never leak stack traces or connection strings. Cap page size and query windows. Use stable cursor pagination on history and incidents (timestamp + ID).

| Method | Endpoint | Purpose |
|---|---|---|
| POST / DELETE | `/api/v1/session` | Login / logout |
| GET | `/api/v1/session` | Current user |
| GET / POST | `/api/v1/monitors` | List / create |
| GET / PATCH / DELETE | `/api/v1/monitors/{id}` | Detail / update / delete |
| POST | `/api/v1/monitors/{id}/pause` | Pause |
| POST | `/api/v1/monitors/{id}/resume` | Resume |
| POST | `/api/v1/monitors/{id}/checks` | Queue manual check (202 + job ID) |
| GET | `/api/v1/monitors/{id}/checks` | Paginated results |
| GET | `/api/v1/monitors/{id}/metrics?window=24h` | Availability, latency, coverage, chart buckets |
| GET | `/api/v1/overview?window=24h` | Dashboard aggregates |
| GET | `/api/v1/incidents` | Filterable incident history |
| GET | `/api/v1/incidents/{id}` | Incident and delivery detail |
| GET / POST | `/api/v1/channels` | List / create notification channels |
| PATCH / DELETE | `/api/v1/channels/{id}` | Update / delete |
| POST | `/api/v1/channels/{id}/test` | Queue a test notification |
| GET / PATCH | `/api/v1/status-page` | Owner's publication settings |
| GET | `/api/v1/public/status/{slug}` | Sanitized public data |
| GET (upgrade) | `/api/v1/ws` | Authenticated realtime events |
| GET | `/health/live`, `/health/ready` | Liveness and readiness |
| GET | `/metrics` | Internal Prometheus endpoint |

Example create-monitor request:

```json
{
  "name": "DocuMind API",
  "url": "https://api.example.com/health",
  "method": "GET",
  "interval_seconds": 60,
  "timeout_ms": 5000,
  "expected_status_min": 200,
  "expected_status_max": 299,
  "failure_threshold": 3,
  "recovery_threshold": 2
}
```

Example realtime event:

```json
{
  "type": "monitor.check.completed",
  "event_id": "018f3c14-1111-7000-8000-000000000001",
  "occurred_at": "2026-12-16T20:00:00Z",
  "monitor_id": "018f3c14-1111-7000-8000-000000000002",
  "data": { "state": "operational", "latency_ms": 142, "http_status": 200 }
}
```

Also emit `incident.opened`, `incident.resolved`, `monitor.updated`, `notification.updated`. Authenticate the upgrade, enforce Origin, cap connections/message sizes, set read/write deadlines and ping/pong, use bounded per-client buffers, disconnect slow clients, and never block the worker on a browser. Reconnect with exponential backoff and refetch affected TanStack Query keys to recover from missed events. Provide periodic polling fallback when disconnected. No secrets in events or query-string auth tokens.

## 9. Alerts and TLS certificates

- Create alert jobs transactionally using the outbox on incident opening/recovery or TLS warning transitions. Dedupe using event/channel keys. TLS expiration reminders should have a documented cooldown per certificate/threshold; reset when certificate changes. Certificate checks apply only to HTTPS and should never disable TLS verification to make a check succeed.
- Use a separate bounded notification worker, retry transient network errors, HTTP 429 (respect bounded Retry-After), and appropriate 5xx responses. Treat most permanent 4xx/configuration errors as terminal. Keep retry attempts limited (e.g. 5) and record status. Redact recipients, credentials and webhook URLs from logs and public responses.
- Support SMTP (Mailpit locally), Slack and Discord adapters. For Slack/Discord, require HTTPS and validate provider-specific webhook host/path against documented allowlists; apply safe DNS/redirect rules. Do not allow arbitrary webhook destinations unless protected by the same security policy. Validate SMTP configuration as operator-controlled; don't expose a generic mail relay.
- Real external providers may deliver duplicates if the process crashes after successful delivery but before persistence. Document at-least-once delivery and best-effort deduplication; do not promise exactly-once notifications over SMTP or external webhooks.
- Provide test-alert action with rate limiting; tests use mocked providers/local Mailpit, not live credentials.

## 10. Security and privacy (non-negotiable)

PulseAPI sends requests to user-supplied URLs, so server-side request forgery (SSRF) is a central design constraint, not an optional enhancement.

- Accept only HTTP and HTTPS, reject embedded credentials, fragments, malformed/ambiguous hostnames, IPv6 zone identifiers and unsupported ports (80/443 by default, additional ports operator-allowlisted). Limit URL length. Canonicalize hostnames and IP representations, including IPv4-mapped IPv6, and validate numeric host representations.
- Resolve every hostname before connection; reject any non-public or special-use destination (loopback, private, link-local, unspecified, multicast, CGNAT, reserved, documentation/benchmark ranges, cloud metadata endpoints, and other relevant IANA special-use ranges). `IsGlobalUnicast` alone is insufficient. Validate every returned address, fail closed on mixed public/private answers, and test IPv4/IPv6 bypasses.
- Use a custom `http.Transport`/`DialContext` that connects to a validated IP, not a hostname that can be resolved a second time. Preserve the original hostname for HTTP Host and TLS SNI/certificate verification. Revalidate on every new connection and redirect; avoid unsafe pooling across policy changes. Disable implicit environment proxies and untrusted CONNECT tunneling. Keep redirects off by default; if enabled, revalidate scheme, host, port and DNS at every hop and never leak credentials cross-origin.
- Use connect, TLS, header, read and total timeouts, cap headers/body diagnostics, close response bodies and limit concurrency/request frequency. Do not use `InsecureSkipVerify`, arbitrary proxy URLs or unbounded response reads. Keep Go runtime and dependencies patched.
- Defense in depth: isolate the probe worker with restricted network egress where deployed; deny metadata and internal network access. Configure an explicit local-development allowlist for **only** named synthetic targets/ports on a dedicated Compose network, with a visible dev-only warning. Do not implement a global `DISABLE_SSRF` switch. Production startup must reject demo allowlist mode. Test that the exception does not permit DB, Redis or metadata access.
- Implement single-owner authentication with Argon2id or bcrypt, random opaque session tokens stored hashed in PostgreSQL, secure HttpOnly SameSite cookies (Secure over HTTPS; explicit local exception), expiry/revocation, origin/CSRF protection for mutations, and rate-limited login. Bootstrap from operator configuration; no default admin password. Do not expose internal endpoints publicly.
- Use parameterized SQL, strict input validation, request body limits, CORS allowlists, ownership checks, safe UI rendering, security headers and authorization on API/WS routes. Only intentionally published fields go to public status pages. Do not trust client-provided IDs/roles.
- Store secrets in environment/local ignored files or a secret manager. Encrypt channel credentials with authenticated encryption (AES-GCM with random nonce; operator-supplied key; rotation/version strategy documented). Do not persist raw probe headers/bodies or put tokens in URLs. Mask sensitive query strings and URLs in logs/traces; prohibit credentials in monitored URLs and warn about query parameters.
- Run containers as non-root where feasible, use minimal images, avoid mounting Docker socket, and bind development ports to localhost. Apply resource limits and retention. Document threat model and residual risks before claiming production readiness.

## 11. Observability

PulseAPI monitors other APIs; Prometheus/Grafana/OpenTelemetry monitor PulseAPI itself. Keep user-facing uptime derived from persisted check results, not internal metric scraping.

Prometheus metrics (define units and bounded labels; no target URLs, monitor IDs, user IDs or raw errors in labels):

- `pulseapi_checks_total{outcome,error_category}` counter; `pulseapi_check_duration_seconds` histogram.
- `pulseapi_jobs_queued` and `pulseapi_workers_active` gauges; `pulseapi_scheduler_lag_seconds` histogram/gauge with documented semantics.
- `pulseapi_job_retries_total`, `pulseapi_notification_attempts_total{channel,outcome}`, `pulseapi_incident_transitions_total{transition}` counters.
- HTTP server request count/duration by route template, method and status class; WS active connections, Redis/DB errors, Go runtime/process metrics.

Provision Grafana data source and version-controlled dashboards: probe success rate, p95 check duration via histogram quantiles, queue depth/lag, worker utilization, HTTP errors, DB/Redis health and notification retries. Include example PromQL and alert rules for sustained scheduler lag, rising internal error rate, worker backlog and missing scrape targets. Internal alert rules can be inspected locally; routing those Prometheus alerts externally is optional, separate from monitor notifications.

Instrument Gin, SQL operations (where supported), queue dispatch/consume, probe timing and notification delivery with OpenTelemetry. Propagate trace context between internal processes via job metadata; do not inject trace headers into arbitrary monitored targets by default. Export OTLP to the Collector, forward to Jaeger; use sampling, bounded attributes, redaction and graceful exporter shutdown. Correlate structured `slog` JSON logs with request/trace IDs. Observability outages must not block core checking.

Liveness confirms process responsiveness. Readiness checks essential dependencies for each process (DB and Redis when queue mode requires it), with a bounded timeout; distinguish optional exporter failure. No secrets in health responses.

## 12. Local development and configuration

Create `compose.yaml` with health checks, startup dependencies, named data volumes and separate internal networks. Include `web`, `api`, `worker`, `migrate`, `postgres`, `redis`, `prometheus`, `grafana`, `otel-collector`, `jaeger`, `mailpit` and opt-in synthetic `demo-targets`. Use multi-stage Dockerfiles. Only publish ports needed by the developer, bound to 127.0.0.1; DB/Redis and metrics endpoints remain internal by default. Configure Grafana credentials explicitly. No paid API keys required.

Suggested host ports (document actual ports and allow override):

| Service | Local URL |
|---|---|
| PulseAPI web | http://localhost:3000 |
| Go API (development only) | http://localhost:8080 |
| Grafana | http://localhost:3001 |
| Prometheus | http://localhost:9090 |
| Jaeger UI | http://localhost:16686 |
| Mailpit UI | http://localhost:8025 |

Provide `.env.example` with placeholders, documented defaults and startup validation. Example names (adapt consistently in source and docs):

```dotenv
APP_ENV=development
HTTP_ADDR=:8080
PUBLIC_APP_URL=http://localhost:3000
DATABASE_URL=postgres://pulseapi:CHANGE_ME@postgres:5432/pulseapi?sslmode=disable
POSTGRES_DB=pulseapi
POSTGRES_USER=pulseapi
POSTGRES_PASSWORD=CHANGE_ME
REDIS_URL=redis://redis:6379/0
QUEUE_DRIVER=redis
WORKER_CONCURRENCY=10
SCHEDULER_TICK=1s
CHECK_RETENTION_DAYS=30
INCIDENT_RETENTION_DAYS=90
ADMIN_EMAIL=admin@example.test
ADMIN_PASSWORD=CHANGE_ME
ENCRYPTION_KEY_BASE64=GENERATE_32_RANDOM_BYTES_BASE64
GRAFANA_ADMIN_PASSWORD=CHANGE_ME
SMTP_HOST=mailpit
SMTP_PORT=1025
OTEL_EXPORTER_OTLP_ENDPOINT=http://otel-collector:4317
OTEL_SERVICE_NAME=pulseapi
```

Provide `make setup` to generate local secrets and create an ignored `.env` without overwriting existing credentials. Reject placeholders in active config; document production TLS, DB SSL, cookie and egress requirements. Supply frontend server-side API URL and public browser API/WS configuration; avoid embedding secrets in `NEXT_PUBLIC_*` variables. Prefer same-origin browser requests via proxy and test WebSocket upgrades. Support both PostgreSQL-only and Redis-backed modes for development and integration tests.

Required developer commands (implement and document; use actual lockfile/package manager):

```bash
make setup       # local configuration and generated secrets
make up          # docker compose up -d --build; migrations + health checks
make migrate     # apply pending SQL migrations explicitly
make seed-demo   # idempotent opt-in seed of synthetic monitors/channels
make logs        # follow application logs
make test        # Go and frontend unit tests
make integration # PostgreSQL/Redis integration suite
make e2e         # Playwright against an isolated running stack
make lint        # backend/frontend formatting and static checks
make down        # stop services, preserve volumes
```

Add a separately named destructive reset command only if useful; require explicit confirmation and document that it removes data. Demo targets must support deterministic healthy, slow, 503 and recovery behavior on an isolated network. Demo controls are never enabled or exposed in production. Make the demo reproducible without depending on third-party endpoints.

## 13. Testing strategy

### Go backend

- Unit: configuration validation, URL/IP normalization and SSRF policy, HTTP status handling, timeout behavior, metric aggregation, scheduler cadence, retry/backoff, TLS warning policy, incident transitions and notification deduplication. Use table-driven tests and `httptest` with an injected test-only dialer/resolver; no real internet dependencies.
- Integration: actual PostgreSQL and Redis using Testcontainers or isolated Compose services. Verify migrations, uniqueness and transactions, multiple scheduler replicas, one active job per monitor, lease expiry/recovery, stale config results, duplicate Redis messages, Redis restart/loss and notification outbox retries. Run against isolated DBs; no production credentials.
- Security regression: loopback/private/special IPs, IPv4-mapped IPv6, metadata addresses, DNS rebinding (fake resolver), mixed answers, malicious redirects, disallowed ports and schemes, response size limits, CSRF, session expiration, unauthorized WS, public data sanitization, and explicit demo allowlist boundaries.
- Concurrency: `go test -race ./...` on supported CI platforms; ensure bounded goroutines and shutdown behavior. Add benchmarks for worker scheduling and aggregations where useful; keep results truthful and separate from GoBench's product purpose.
- Add representative fuzz tests for URL validation/parsing and input decoding where practical. Test failures using stable clocks/fixtures, not timing-sensitive sleeps.

### Next.js frontend

- Vitest + React Testing Library: monitor form validation, loading/error/empty states, chart formatting, accessibility, status mapping and realtime reconnection/invalidation behavior.
- Playwright: login, create monitor, healthy probe, induced outage, incident opens after configured threshold, notification captured in Mailpit, recovery closes incident, history and metrics update, pause/resume, status page redaction and responsive layout. Use bounded polling and deterministic demo targets rather than fixed long sleeps. Test WebSocket reconnect and REST fallback.
- Cover timezone display, no-data semantics and safe handling of unexpected API responses. Use mocked server responses only for unit tests; E2E must exercise the actual backend and storage.

### Quality goals

Prefer meaningful behavioral tests over artificial coverage chasing. Target at least 80% statement coverage for core domain/probe policy packages if practical; report actual coverage and gaps, never fabricate numbers. Document exact commands and actual outcomes in implementation status. No skipped security tests to achieve green CI.

## 14. GitHub Actions CI/CD

Create `.github/workflows/ci.yml` for pull requests and pushes to the default branch. Use least-privilege permissions and pinned action versions (prefer commit SHA where practical), dependency lockfiles, and caches scoped to those lockfiles. Never expose secrets to untrusted pull requests.

Jobs:

1. Go: gofmt check, go vet, golangci-lint, `go test ./...`, race tests and coverage artifacts.
2. Frontend: reproducible dependency install, ESLint, TypeScript typecheck, Vitest, production Next.js build.
3. Integration: provision isolated Postgres/Redis services or use Testcontainers; migrate and run integration tests, including duplicate delivery and recovery.
4. E2E: start Compose stack with generated test credentials, wait for readiness, seed fixtures, run Playwright and retain failure traces/screenshots with no credentials or sensitive data.
5. Containers: build API/worker/web images; run a vulnerability scan with documented handling of findings and false positives. Optionally use `govulncheck` and dependency auditing.
6. Validate OpenAPI and configuration; verify setup documentation on a clean checkout where feasible.

CI is required; CD consists initially of reproducible image builds and optional manually approved release workflow. Do not publish images, deploy infrastructure or create cloud accounts without owner approval. CI runner quotas and hosted infrastructure can incur costs; the local stack itself needs no subscription.

## 15. Milestones and acceptance criteria

| Phase | Deliverable | Exit criteria |
|---|---|---|
| 0 — Foundations | Repo, toolchain, Docker, migrations, CI skeleton, OpenAPI draft, threat model | Clean checkout starts baseline services; config validated; no secrets tracked |
| 1 — Core monitoring | Gin REST, auth, monitor CRUD, safe Go probes, PostgreSQL scheduler and worker pool | A healthy and failing target produce persisted results; invalid URLs rejected; concurrency and recovery tests pass |
| 2 — Dashboard | Next.js responsive UI, monitor detail, incident engine, charts and history | Real API data visible; deterministic failure and recovery update incidents; no-data states correct |
| 3 — Async & realtime | Redis Streams, reconciliation, aggregate cache, WebSockets | Duplicate/replayed jobs safe; Redis restart recovers; WS updates and reconnect fallback work |
| 4 — Notifications & status | Outbox, SMTP/Mailpit, Slack/Discord adapters, SSL expiry, public status page | One logical notification per transition, retries observable, sanitized public status, TLS tests pass |
| 5 — Observability | Prometheus, Grafana, OTel Collector, Jaeger, structured logs and health endpoints | Metrics scraped, dashboards provisioned, internal alerts evaluate, traces visible across API/worker; no secret leakage |
| 6 — Quality & delivery | Full test suite, security review, CI, README, demo, architecture docs | Fresh environment reproduces demo and all required tools are integrated; test results accurately documented |

Do not jump to optional distributed regions until all required acceptance criteria are addressed. At each phase list changed files, verify commands and outcomes, and continue to the next phase unless an approval or unavailable dependency genuinely blocks it.

## 16. Demonstration scenario (portfolio walkthrough)

1. Start the local stack and log in using generated development credentials.
2. Register the synthetic healthy API, a slow API and a controllable failure API; configure 30-second scheduled checks or a documented accelerated **test-only** interval.
3. Show response times and uptime history in PulseAPI. Trigger a 503 on the controllable target and observe degraded state followed by an incident after the configured failure threshold.
4. Inspect the incident and corresponding email in Mailpit. Confirm that additional failed checks do not create new logical opening alerts.
5. Restore the target and observe recovery, a resolved incident, and a recovery notification.
6. Show Grafana's operational metrics and inspect an internal trace in Jaeger. Show a safe public status page.
7. Optionally restart Redis/worker during the demo and show durable recovery without duplicate results. Demonstrate a blocked unsafe target in a controlled test (never probe actual internal/metadata infrastructure).

Capture genuine screenshots from the running app (overview, monitor detail, incident, Grafana, Jaeger), or explicitly note if screenshot tooling is unavailable. Label demo values and fixtures; never present invented benchmarks as measured results.

## 17. Public GitHub README requirements

Use this draft positioning:

> PulseAPI is a self-hosted API uptime and latency monitoring platform built with Go and Next.js. It uses concurrent HTTP probes, durable PostgreSQL scheduling, Redis Streams, real-time dashboards and OpenTelemetry-based observability to detect incidents and notify operators.

Include project status and limitations, feature list, actual screenshots, architecture diagram, stack, prerequisites, quick start, environment configuration, demo walkthrough, testing commands and results, API docs link, security/SSRF design, data retention, alert delivery semantics, contribution guidance and MIT license. Include CI badge only after workflow exists (no fake green status). Do not claim production deployment, high availability, throughput or scalability numbers without evidence. Distinguish implemented features from roadmap.

Suggested GitHub description: `Self-hosted API uptime and latency monitoring with Go, Next.js, PostgreSQL, Redis and OpenTelemetry.`

Suggested topics: `golang`, `gin`, `nextjs`, `postgresql`, `redis-streams`, `api-monitoring`, `uptime-monitoring`, `prometheus`, `grafana`, `opentelemetry`, `websocket`, `docker`, `playwright`, `observability`.

## 18. Future roadmap (explicitly out of initial scope)

- Multi-region agents with signed registration, location-aware aggregation and per-region alert policy.
- Multi-tenant teams, RBAC, OIDC/SSO, audit events and formal tenant-isolation testing.
- Custom assertions, TCP/DNS monitors, browser journeys, maintenance windows and incident subscriptions.
- Aggregate retention tiers/partitioning, horizontal scaling measured with reproducible benchmarks, OpenTelemetry log pipelines and managed deployment.
- Optional GoBench integration: link scheduled monitoring evidence to a separate, explicitly authorized performance-test report; never trigger load tests automatically when monitoring detects an incident.

## 19. Definition of done

- [ ] All required stack components are actually integrated, not merely listed as dependencies.
- [ ] Clean setup and seeded demo work locally without paid services.
- [ ] Monitor CRUD, scheduling, check results, metrics, incidents, notifications, realtime updates, TLS and public status page are functional.
- [ ] PostgreSQL remains the durable source of truth; Redis duplicates and outages are handled safely.
- [ ] SSRF, authentication, secret management, public-data minimization and resource controls are tested and documented.
- [ ] Prometheus, provisioned Grafana dashboards, OTel Collector and Jaeger work in the local stack.
- [ ] Go tests, frontend tests, integration tests, Playwright and CI are present; actual execution results recorded.
- [ ] Public README, architecture/security docs, OpenAPI, migration scripts, Docker configuration and MIT license are included.
- [ ] No credentials, unverified performance claims, invented screenshots or unsupported production-readiness claims.
- [ ] Remaining limitations and any deviations from this brief are recorded in `docs/implementation-status.md`.

**Start now:** inspect the repository, create a short implementation plan mapped to these milestones, then implement phase 0 and continue through the remaining phases. Run and verify the project wherever the environment permits. If a step genuinely requires owner approval, ask only for that step and continue independent work. Finish with a concise implementation report containing actual commands, test outcomes, local startup instructions, known limitations and next steps.
