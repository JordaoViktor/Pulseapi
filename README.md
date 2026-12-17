# PulseAPI

> PulseAPI is a self-hosted API uptime and latency monitoring platform built with Go and Next.js. It uses concurrent HTTP probes, durable PostgreSQL scheduling, Redis Streams, real-time dashboards and OpenTelemetry-based observability to detect incidents and notify operators.

**License:** MIT · **Local cost:** zero infrastructure fees with Docker Compose and open-source tools.

## Project status

PulseAPI is a portfolio-grade, self-hosted **single-owner** monitoring application. It is not presented as a multi-tenant SaaS: tenant isolation, RBAC and SSO are not implemented. See [docs/implementation-status.md](docs/implementation-status.md) for the exact commands that were run, verified outcomes and remaining limitations. The original brief lives in [docs/IMPLEMENTATION.md](docs/IMPLEMENTATION.md).

## Screenshots from the running application

Captured from the real Docker Compose stack (Go API, worker, Next.js production build, PostgreSQL, Redis, Prometheus, Grafana, Jaeger, Mailpit, synthetic demo targets). Monitors are labeled demo fixtures; values are real probe results from those runs, not fabricated production metrics.

| Overview | Monitor detail |
|---|---|
| ![Overview](docs/screenshots/overview.png) | ![Monitor detail](docs/screenshots/monitor-detail.png) |

| Incident detail | Alerts and deliveries |
|---|---|
| ![Incident detail](docs/screenshots/incident-detail.png) | ![Alerts](docs/screenshots/alerts.png) |

| Public status page | Dark mode | Mobile |
|---|---|---|
| ![Public status](docs/screenshots/public-status.png) | ![Dark overview](docs/screenshots/overview-dark.png) | ![Mobile](docs/screenshots/overview-mobile.png) |

| Grafana dashboard | Jaeger traces | Mailpit alerts | Prometheus targets |
|---|---|---|---|
| ![Grafana](docs/screenshots/grafana.png) | ![Jaeger](docs/screenshots/jaeger.png) | ![Mailpit](docs/screenshots/mailpit.png) | ![Prometheus](docs/screenshots/prometheus-targets.png) |

## Features

- **HTTP(S) monitoring** — GET/HEAD probes, expected status ranges, configurable interval (30s minimum; test-only override for demos), timeout, optional validated redirects (max 3 hops), failure/recovery thresholds and TLS expiry warnings.
- **SSRF-safe probing** — URL canonicalization, DNS resolution checks on every connection, IPv4/IPv6 special-use range blocking, pinned-IP dialing with original Host/SNI preserved, no environment proxies or `InsecureSkipVerify`, explicit named demo allowlist that production startup rejects.
- **Durable scheduling** — PostgreSQL-backed scheduler with `FOR UPDATE SKIP LOCKED`, coalesced overdue slots, expiring job leases, fencing tokens, one running probe per monitor, config-version stale-result protection and idempotent result storage.
- **Redis Streams acceleration** — consumer groups, `XAUTOCLAIM`, durable dispatch markers and a PostgreSQL reconciliation loop that recovers from Redis restarts or lost messages. `QUEUE_DRIVER=postgres` runs the baseline without Redis.
- **Incident engine** — degraded/down transitions, one open incident per monitor, deduplicated outbox events on open/recovery, administrative resolution on pause, explicit deletion policy.
- **Notifications** — SMTP (Mailpit locally), Slack and Discord webhook adapters, AES-GCM encrypted channel configs, redacted summaries/errors, bounded retries with backoff and Retry-After handling, delivery history and rate-limited test alerts.
- **Dashboard** — Next.js App Router + Tailwind + shadcn-style Radix components + TanStack Query + Recharts; overview, monitors, monitor detail, incidents, alerts, status-page settings and public status page; light/dark mode, responsive layout, accessible chart summaries and no-data semantics.
- **Realtime and fallback** — authenticated WebSocket events (with origin checks, ping/pong, bounded buffers and slow-client disconnects), automatic REST invalidation on reconnect and 10-second polling fallback when disconnected.
- **Public status page** — opt-in slug, selected monitors with safe labels, 24h aggregates/buckets and sanitized incident summaries; never exposes URLs, headers, raw errors or internal metadata.
- **Observability** — Prometheus metrics on API and worker, provisioned Grafana datasource/dashboard, alert rules, OTLP traces to Collector → Jaeger, structured `slog` JSON logs with request/trace IDs, `/health/live` and `/health/ready`.
- **Quality** — Go unit/security/concurrency tests with the race detector, PostgreSQL integration tests (including a full worker/outbox/delivery pipeline test), Vitest + React Testing Library, Playwright E2E spec, OpenAPI 3 contract, CI workflow and container scanning.

## Architecture

```mermaid
flowchart TB
    UI[Next.js dashboard / status page] -->|REST + WebSocket| API[Gin API]
    API --> DB[(PostgreSQL)]
    API --> RC[(Redis cache / PubSub)]
    S[Go scheduler] -->|Claim due monitors, persist jobs| DB
    S -->|Dispatch durable job IDs| RC
    RC --> W[Go worker pool]
    W -->|SSRF-safe HTTP probes| T[Monitored endpoints]
    W -->|Results + incidents + outbox in one tx| DB
    DB --> O[Outbox dispatcher]
    O --> RC
    O --> N[Notification workers]
    N --> M[Mailpit / SMTP]
    N --> X[Slack / Discord webhooks]
    API --> P[Prometheus]
    S --> P
    W --> P
    N --> P
    P --> G[Grafana]
    API --> C[OTel Collector]
    W --> C
    C --> J[Jaeger]
```

PostgreSQL is the durable source of truth. Redis is a rebuildable accelerator for queue dispatch, aggregate caching and realtime fan-out; when it is unavailable the worker keeps durable jobs in PostgreSQL and reconciliation re-dispatches them. See [docs/architecture.md](docs/architecture.md) for components, data model, reliability semantics and metric definitions.

## Technology stack

| Layer | Technology |
|---|---|
| Backend | Go 1.26, Gin, pgx/v5, goose migrations, coder/websocket |
| Persistence / queue | PostgreSQL 16, Redis 7 Streams + Pub/Sub |
| Probing | Go `net/http`, `net`, `crypto/tls`, `httptrace` with custom SSRF-safe transport |
| Observability | Prometheus client, Grafana, OpenTelemetry SDK, OTLP Collector, Jaeger, `slog` JSON |
| Frontend | Next.js 15 App Router, React 19, TypeScript, Tailwind CSS 3, shadcn-style Radix UI, TanStack Query, Recharts, Lucide |
| Tests / quality | Go testing + race + integration, Testcontainers-compatible env-based suite, Vitest, React Testing Library, Playwright, ESLint, golangci-lint, GitHub Actions, Trivy |
| Local infra | Docker Compose, Mailpit, synthetic demo-targets (opt-in profile) |

Dependencies are pinned in `apps/backend/go.mod`/`go.sum` and `apps/web/package-lock.json`; container image tags are pinned in `compose.yaml` and Dockerfiles.

## Prerequisites

- Docker Engine / Docker Desktop with Docker Compose v2
- GNU Make and Python 3 (for `make setup`)
- Go 1.26.12+ and Node.js 24+ with npm for host-side tests/development

## Quick start

```bash
make setup       # generates ignored .env with random secrets (idempotent)
make up          # builds and starts web, api, worker, migrate, postgres, redis, observability, mailpit
make seed-demo   # optional idempotent synthetic demo data (requires demo targets for checks)
docker compose --profile demo up -d demo-targets
```

Local URLs:

| Service | URL |
|---|---|
| PulseAPI web | http://localhost:3000 |
| Go API (development only) | http://localhost:8080 |
| Grafana | http://localhost:3001 |
| Prometheus | http://localhost:9090 |
| Jaeger UI | http://localhost:16686 |
| Mailpit UI | http://localhost:8025 |

All published ports are bound to `127.0.0.1` and can be overridden with `WEB_PORT`, `API_PORT`, `PROMETHEUS_PORT`, `GRAFANA_PORT`, `JAEGER_PORT`, `MAILPIT_PORT`, `DEMO_TARGETS_PORT` (plus `PUBLIC_API_BASE`/`PUBLIC_WS_BASE` for the web build). PostgreSQL and Redis are not published; they live on an internal Compose network. The seeded owner login is `ADMIN_EMAIL` / `ADMIN_PASSWORD` from `.env`. No default password is committed; placeholder values are rejected at startup.

### Developer commands

```bash
make setup       # local configuration and generated secrets
make up          # docker compose up -d --build; migrations + health checks
make migrate     # apply pending SQL migrations explicitly
make seed-demo   # idempotent opt-in seed of synthetic monitors/channels/status page
make logs        # follow application logs
make test        # Go and frontend unit tests
make integration # PostgreSQL/Redis integration suite (requires TEST_DATABASE_URL; Redis test also needs TEST_REDIS_URL)
make e2e         # Playwright against an isolated running stack
make lint        # backend/frontend formatting and static checks
make down        # stop services, preserve volumes
make reset-destructive  # remove containers AND volumes (explicit confirmation required)
```

For host-side integration tests against a local PostgreSQL:

```bash
createdb pulseapi_test
cd apps/backend
TEST_DATABASE_URL="postgres://$(whoami)@localhost:5432/pulseapi_test?sslmode=disable" \
  go test -race -tags=integration ./tests/integration/...
```

## Demo walkthrough

1. `make setup && make up && docker compose --profile demo up -d demo-targets && make seed-demo`.
2. Open http://localhost:3000 and sign in with the credentials from `.env`.
3. The seeded monitors check the synthetic healthy, slow and controllable endpoints every 30 seconds.
4. Force an outage: `curl -X POST "http://localhost:9100/control?mode=503"`. Within the configured failure threshold the monitor becomes degraded/down and an incident opens.
5. Open the incident detail and Mailpit (http://localhost:8025). One opening email is delivered; further failed checks do not create new opening alerts.
6. Restore the target: `curl -X POST "http://localhost:9100/control?mode=healthy"`. After the recovery threshold the incident resolves and a recovery notification is sent.
7. View the public status page at http://localhost:3000/status/demo-status (seeded, sanitized).
8. Inspect Grafana (http://localhost:3001) and Jaeger (http://localhost:16686). Restart Redis (`docker compose restart redis`) or the worker and confirm durable recovery without duplicate results.
9. Unsafe destinations are rejected by the API (private, loopback, link-local/metadata, non-allowlisted ports). The demo allowlist permits only `demo-targets:9100` on the dedicated demo network and still rejects loopback/metadata addresses.

`ALLOW_TEST_INTERVALS=true` permits 5-second intervals for local/E2E demos only; production startup rejects it.

## Configuration

Copy `.env.example` (or run `make setup`). Key variables:

| Variable | Purpose |
|---|---|
| `APP_ENV` | `development`, `test` or `production`; production rejects demo allowlists, test intervals, HTTP app URL and `sslmode=disable` |
| `PUBLIC_APP_URL`, `CORS_ALLOWED_ORIGINS` | Browser origin, cookie `Secure` decision, CORS/CSRF/WS origin allowlist |
| `DATABASE_URL`, `POSTGRES_*` | PostgreSQL connection and Compose database credentials |
| `REDIS_URL`, `QUEUE_DRIVER` | `redis` for Streams acceleration or `postgres` for the durable baseline without Redis |
| `WORKER_CONCURRENCY`, `SCHEDULER_TICK` | Bounded probe workers and scheduler tick |
| `CHECK_RETENTION_DAYS`, `INCIDENT_RETENTION_DAYS` | Batched retention cleanup windows (default 30 / 90 days) |
| `ADMIN_EMAIL`, `ADMIN_PASSWORD` | Single-owner bootstrap account (never a default password) |
| `ENCRYPTION_KEY_BASE64` | 32-byte AES-256-GCM key for channel configs; rotate with `OLD_ENCRYPTION_KEY_BASE64=<old> make rotate-key` after updating the key, then restart api/worker |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_FROM`, ... | Operator-controlled SMTP relay (Mailpit locally) |
| `OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_SERVICE_NAME` | OTLP trace export (empty disables) |
| `DEMO_ALLOWED_HOSTS` | Exact `host:port` entries for synthetic demo targets; must be empty in production |

Frontend build-time browser configuration uses `NEXT_PUBLIC_API_BASE` and `NEXT_PUBLIC_WS_BASE` (defaults `http://localhost:8080` / `ws://localhost:8080`). No secrets belong in `NEXT_PUBLIC_*`. In production, place the web app and API behind the same origin/reverse proxy so cookies remain first-party.

## Testing and verified results

Commands actually run during implementation (details in [docs/implementation-status.md](docs/implementation-status.md)):

| Check | Command | Result |
|---|---|---|
| Backend unit + race | `cd apps/backend && go test -race ./...` | Pass |
| Core coverage | `go test -cover ./internal/{config,ssrf,probe,incidents,metrics,auth,scheduler,notifications}` | config 79.1%, ssrf 81.6%, probe 83.8%, incidents 89.3%, metrics 84.8%, auth 83.3%, scheduler 85.7%, notifications 39.4% |
| Integration (PostgreSQL) | `TEST_DATABASE_URL=... go test -race -tags=integration ./tests/integration/...` | Pass (5 tests incl. full worker/outbox/delivery pipeline); Redis test skipped locally because Redis was unavailable |
| Frontend unit | `cd apps/web && npm test` | 13 tests passed |
| Frontend lint/types/build | `npm run lint && npm run typecheck && npm run build` | Pass |
| Production dependency audit | `npm audit --omit=dev` | 0 vulnerabilities |
| OpenAPI contract | `npx @redocly/cli@1.27.0 lint contracts/openapi.yaml` | Valid, 0 warnings (`.redocly.yaml` documents disabled style-only rules) |
| Config validation | `go run ./cmd/api -check-config` with generated `.env` | `config ok` |
| Compose syntax | `docker compose --profile demo config --quiet` | Valid |
| Docker Compose stack | `docker compose --profile demo up -d --build` | All services healthy (api, worker, web, postgres, redis, prometheus, grafana, jaeger, otel-collector, mailpit, demo-targets) |
| Redis integration test | `TEST_REDIS_URL=redis://127.0.0.1:<published>/15 go test -tags=integration -run TestRedisQueueWhenAvailable ...` | Passed against the Compose Redis |
| Playwright E2E | `npx playwright test` against the Compose demo stack | 2 passed (auth redirect, monitor lifecycle + incident/dedup + recovery email + status page redaction + mobile) |
| Grafana/Prometheus/Jaeger/Mailpit runtime | Provisioned stack + UI checks | Verified; screenshots captured |
| `golangci-lint` v2.16.0, `promtool` v2.55.1 | `golangci-lint run`, `promtool check config/rules` | 0 issues; config and 4 alert rules valid |
| Container scan | `trivy image --severity HIGH,CRITICAL --ignore-unfixed pulseapi-api:latest pulseapi-web:latest` | 0 findings on both images (Go 1.26.12, Alpine 3.25.1) |
| Dependency audit | `npm audit` (prod and dev) | 0 vulnerabilities (ESLint 9 flat config) |

Local verification also passed: Go 1.26.12 / Alpine 3.25.1 image rebuild, Trivy HIGH/CRITICAL scan (0 findings), ESLint 9 migration and full `npm audit` (0 vulnerabilities). Remaining known gaps are tracked in `docs/implementation-status.md` (live Slack/Discord provider tests and future roadmap items).

## API

The HTTP contract is documented in [contracts/openapi.yaml](contracts/openapi.yaml) (OpenAPI 3.0.3). REST resources live under `/api/v1`; errors are stable JSON objects with `code`, `message`, `request_id` and optional `fields`. Sessions use an opaque HttpOnly SameSite=Lax cookie; mutations require `X-Requested-With: pulseapi` or an allowlisted `Origin`. Realtime events are delivered over `/api/v1/ws`.

## Security and SSRF

PulseAPI actively requests user-supplied URLs, so SSRF is a core constraint rather than an add-on. See [docs/security.md](docs/security.md) for the full threat model, tested bypass cases and production checklist. Highlights:

- Only `http`/`https`, no credentials/fragments/zone identifiers/ambiguous numeric hosts, ports 80/443 unless a named demo host is allowlisted.
- Every DNS answer is validated; mixed public/private answers fail closed; IPv4-mapped IPv6 is unmapped; special-use, loopback, private, link-local, metadata, multicast, documentation and benchmark ranges are blocked.
- Connections are dialed to the validated IP while preserving Host/SNI; DNS is revalidated on every new connection and redirect hop; environment proxies and redirects are disabled by default.
- Session tokens are stored hashed, Argon2id password hashing, login rate limiting, CSRF/origin checks, security headers, request body limits, parameterized SQL and safe public status projection.
- Channel credentials use AES-GCM with a random nonce and operator-supplied key; destinations are redacted in summaries, public data and logs.
- Production startup rejects the demo allowlist and test intervals.

## Data retention and alert semantics

- Default retention: check results 30 days, incidents 90 days (configurable). Cleanup runs hour-batched in the worker and never removes jobs with pending side effects or resolved incidents with pending deliveries. History older than retention is permanently lost.
- Availability = successful completed scheduled probes / completed scheduled probes in the window; `N/A` when no probes completed. Missed slots/paused periods are not successes; expected vs completed is reported as coverage. Manual checks are excluded by default.
- Latency is monotonic elapsed wall time from request start through response header receipt, including DNS/connect/TLS when applicable; p50/p95 are exact nearest-rank over raw successful probes (never averaged percentiles). Optional `httptrace` stage timings are stored per check.
- Monitor states: `pending`, `operational`, `degraded`, `down`, `paused`. An incident opens at the failure threshold, the monitor remains `down` until the recovery threshold, and pause resolves open incidents with reason `paused`. Major config changes bump `config_version`, reset streaks and stale out-of-date jobs/results. Deleting a monitor permanently removes its history and incidents.
- Notifications are **at-least-once**: a crash after external delivery but before persistence may duplicate a message; open/resolve outbox events are deduplicated per incident/channel, and TLS reminders are deduplicated per certificate + threshold. SMTP/webhooks are retried with bounded backoff (5 attempts); permanent configuration/4xx errors are terminal.

## Repository layout

```text
apps/backend/        Go API, worker, migrate and demo-targets binaries
  internal/          config, ssrf, probe, scheduler, incidents, metrics,
                     notifications, queue, cache, realtime, auth, store/postgres,
                     observability, worker, httpapi
  migrations/        SQL migrations (goose, embedded)
  tests/integration/ PostgreSQL/Redis integration suite
apps/web/            Next.js dashboard, public status page, Vitest and Playwright
contracts/openapi.yaml
infra/               Prometheus rules, Grafana provisioning/dashboard, OTel Collector
docs/                architecture, security, implementation status, decisions, screenshots
compose.yaml         Local stack (web, api, worker, migrate, postgres, redis, observability, mailpit, demo-targets)
```

## Limitations and roadmap

- Single-region, single-owner deployment; no multi-tenant isolation, RBAC, OIDC/SSO or billing.
- No custom headers/secrets, request bodies, non-GET/HEAD methods, TCP/DNS/browser checks, maintenance windows or multi-region probes.
- Redis login/test rate limits are partly in-memory/API-scoped; multi-replica deployments should enforce limits at the edge.
- Docker Compose, Redis integration, Playwright E2E, Grafana and Jaeger were not runnable in the local verification environment; CI is configured to run them.

## Contributing

Run `make lint` and `make test` (and `make integration` with a test PostgreSQL) before opening a pull request. Keep API behavior documented in `contracts/openapi.yaml`, update `docs/implementation-status.md` with real command outcomes, and never commit secrets, fabricated benchmarks or unverified screenshots. Add tests for security-sensitive changes.

## License

MIT — see [LICENSE](LICENSE).
