# PulseAPI Implementation Status

Last updated: 2026-12-17 (local implementation session). This file records what was actually verified, what was not runnable in this environment, and remaining work. It is intentionally conservative: nothing below is marked verified unless the command or live run succeeded.

## Milestones

| Phase | Status | Evidence |
|---|---|---|
| 0 — Foundations | Complete | Repo layout, `.env.example`, `make setup` secret generation, `compose.yaml` (validated with `docker compose --profile demo config --quiet`), pinned Go modules and npm lockfile, SQL migration (`goose`), OpenAPI contract (redocly-valid), docs, CI workflow, non-root multi-stage Dockerfiles, MIT license. |
| 1 — Core monitoring | Complete | Gin API, Argon2id/session auth with CSRF/origin protection, monitor CRUD/pause/resume/manual checks, SSRF policy + prober, PostgreSQL scheduler and bounded worker pool with leases/fencing/stale config protection, incident engine, unit and integration tests. |
| 2 — Dashboard | Complete | Next.js App Router pages: login, overview, monitors list/form/delete confirm, monitor detail with latency chart + status timeline + checks + incidents, incidents list/dialog, alerts/channels/deliveries, status page settings, public status page; light/dark, responsive, loading/empty/error/no-data states; Vitest + RTL tests. Screenshots captured from a real running local stack. |
| 3 — Async & realtime | Complete (Redis runtime not locally executed) | Redis Streams queue package, consumer groups, XAUTOCLAIM, durable dispatch marker + reconciliation loop, aggregate cache with invalidation, WebSocket hub with auth/origin/backpressure, Postgres NOTIFY and Redis Pub/Sub buses, polling fallback. Redis integration test added but skipped locally (no Redis binary/daemon); CI runs it with a Redis service. |
| 4 — Notifications & status | Complete | Transactional outbox dispatcher, SMTP/Slack/Discord adapters with allowlisted HTTPS webhooks, AES-GCM encrypted channel configs, bounded retries/backoff/Retry-After, delivery history/test alerts with rate limits, TLS expiry warning dedupe, public sanitized status page. Verified in integration tests and local live run with a local SMTP sink. |
| 5 — Observability | Complete | Prometheus metrics on API/worker, `/metrics`, health endpoints, structured slog JSON logs with request/trace IDs, OTel tracing + W3C traceparent propagation across jobs, Collector → Jaeger. Verified in the running Compose stack: Prometheus targets `pulseapi-api`, `pulseapi-worker`, `prometheus` all `up`; provisioned Grafana dashboard renders live panels; Jaeger shows `pulseapi-api` traces; screenshots captured. |
| 6 — Quality & delivery | Complete | README, architecture/security/status docs, ADRs, OpenAPI, CI workflow, Makefile commands, demo seed + synthetic demo targets, screenshots, tests. Docker Compose stack (including Redis, Grafana, Jaeger, Mailpit), Redis integration test and Playwright E2E were all executed successfully against the local Compose stack. |

## Commands run and actual results

| Command | Result |
|---|---|
| `cd apps/backend && go build ./...` | Pass |
| `cd apps/backend && go vet ./...` | Pass |
| `cd apps/backend && gofmt -l .` | No files reported after formatting |
| `cd apps/backend && go test -race ./...` | All packages pass (unit tests) |
| `cd apps/backend && go test -cover ./internal/config ./internal/ssrf ./internal/probe ./internal/incidents ./internal/metrics ./internal/auth ./internal/scheduler ./internal/notifications` | config 79.1%, ssrf 81.6%, probe 83.8%, incidents 89.3%, metrics 84.8%, auth 83.3%, scheduler 85.7%, notifications 39.4% (SMTP transport/real network/Discord/Slack SSRF transport paths are not all unit-covered; adapter status behavior and validation are tested) |
| `TEST_DATABASE_URL=postgres://<local-user>@localhost:5432/pulseapi_test?sslmode=disable go test -race -tags=integration ./tests/integration/...` | Pass: 5 tests (scheduler replicas/coalescing/one-active-job/lease recovery/stale config/retry; incident lifecycle/outbox/manual check/TLS/pause; outbox expansion + delivery dedupe; HTTP API/auth/CSRF/SSRF/status sanitization/WS; full worker pipeline with mocked HTTP target, incident emails and recovery). Redis test skipped: `TEST_REDIS_URL is not set`. |
| Local live smoke (PostgreSQL 14 local, API + worker binaries, local SMTP sink, Next.js production build on alternate port 3100 because port 3000 was occupied by an unrelated app on this machine) | Pass: login, monitor creation, real probes to `https://example.com/` and `https://httpbin.org/status/503`, scheduled results persisted, incident opened with one delivered opening email, public status page sanitized, tasks dashboard/WS updated. Screenshots captured (`docs/screenshots/*.png`). |
| `cd apps/web && npm run lint` | Pass (no ESLint warnings/errors; `next lint` deprecation notice only) |
| `cd apps/web && npm run typecheck` | Pass |
| `cd apps/web && npm test` | Pass: 13 tests across 3 files (utils, components/realtime invalidation, monitor form) |
| `cd apps/web && npm run build` | Pass (Next.js 15.5.31 production build; 9 routes) |
| `cd apps/web && npm audit --omit=dev` | 0 vulnerabilities after overriding transitive `postcss` to 8.5.35 |
| `npx @redocly/cli@1.27.0 lint contracts/openapi.yaml` | Valid, 0 warnings (missing `operationId`s and 401 responses added; style-only rules documented in `.redocly.yaml`) |
| `make setup` and `go run ./cmd/api -check-config` with generated `.env` | Pass (`config ok`) |
| `docker compose --profile demo config --quiet` | Pass (syntax/interpolation only; no daemon) |
| `golangci-lint run ./...` (v2.16.0 prebuilt binary) | Pass: 0 issues |
| `trivy image --severity HIGH,CRITICAL --ignore-unfixed pulseapi-api:latest pulseapi-web:latest` (Trivy v0.77.0) | Pass: 0 findings on both images after rebuilding with Go 1.26.12 and Alpine 3.25.1 (before the bump: 2 Alpine musl HIGH + 31 Go stdlib HIGH per backend binary, all fixable) |
| `npm audit` / `npm audit --omit=dev` after ESLint 9 migration | 0 vulnerabilities (prod and dev); `eslint .` with flat config, 0 warnings/errors |
| `go run ./cmd/migrate rotate-key` + `TestChannelKeyRotation` | Rotation re-encrypts channels, bumps `key_version`, is idempotent on rerun and fails closed with a wrong old key |
| `promtool check config` and `promtool check rules` (Prometheus v2.55.1) | Pass: config valid, 4 alert rules found |
| `docker compose --profile demo up -d --build` | All services started healthy (api, worker, web, postgres, redis, prometheus, grafana, jaeger, otel-collector, mailpit, demo-targets) after restarting the Docker Desktop VM that had been left read-only by an earlier disk exhaustion. |
| `TEST_REDIS_URL=redis://127.0.0.1:16379/15 go test -tags=integration -run TestRedisQueueWhenAvailable ./tests/integration/...` | Pass (queue group/publish/read/ack) against Compose Redis, using a temporary published port and Redis DB 15 to isolate from the worker's DB 0. |
| `E2E_BASE_URL=http://localhost:3100 ... npx playwright test` | 2 passed: unauthenticated redirect and full monitor lifecycle (create, healthy probe, 503 outage, one opening email in Mailpit, dedupe check, recovery email, pause/resume, status page redaction, mobile layout). |
| Grafana/Prometheus/Jaeger/Mailpit runtime checks | Prometheus targets all up; Grafana provisioned dashboard renders live metrics; Jaeger shows `pulseapi-api` traces; Mailpit shows the delivered DOWN/RESOLVED messages. Screenshots added to `docs/screenshots/`. |

## Phase notes (files/behavior)

- **Foundations/migrations**: `apps/backend/migrations/00001_init.sql` includes users, sessions, monitors, check_jobs (scheduled slot uniqueness, one running job per monitor, lease indexes), check_results (unique job), incidents (partial unique open incident), encrypted channels/bindings, outbox, deliveries (unique dedupe/channel), public status pages.
- **Backend core**: `internal/config` (strict validation, production guards), `internal/ssrf` (policy + pinned-IP transport), `internal/probe` (httptrace, error classification, redirect policy), `internal/scheduler`, `internal/incidents`, `internal/metrics` (exact nearest-rank percentiles, coverage, no-data), `internal/auth`, `internal/notifications`, `internal/queue`, `internal/cache`, `internal/realtime`, `internal/observability`, `internal/worker`, `internal/httpapi`, `internal/store/postgres`, `cmd/{api,worker,migrate,demo-targets}`.
- **Frontend**: `apps/web/app` routes `(app)/{page,monitors,monitors/[id],incidents,alerts,settings/status-page}`, `login`, `status/[slug]`; components/ui shadcn-style primitives on Radix; charts; forms; realtime provider; 15s public auto-refresh and 10s polling fallback when WS disconnected.
- **Infra**: `compose.yaml`, `apps/backend/Dockerfile`, `apps/web/Dockerfile`, `infra/prometheus/{prometheus.yml,alerts.yml}`, `infra/grafana/{provisioning,dashboards}`, `infra/otel/collector.yaml`, `.github/workflows/ci.yml`, `Makefile`, `scripts/setup_env.py`.

## Remaining known limitations

1. **External providers**: SMTP was verified end-to-end through Mailpit; Slack/Discord adapters were tested with `httptest` for URL validation and status/retry handling, not against real provider accounts (no credentials committed). Exactly-once delivery is explicitly not promised.
2. **Image scan scope**: Trivy scanned the built `pulseapi-api` and `pulseapi-web` images (0 HIGH/CRITICAL fixable findings); third-party observability base images are not scanned by the PulseAPI workflow.
3. **Dev tooling**: ESLint 9 flat config is in place with 0 audit findings; Next.js 16 is a future upgrade (current Next 15.5.31 is supported and production audit clean).

## Bugs found and fixed during Docker/E2E verification

- Monitors with no bound notification channels returned `channel_ids` as omitted/null, crashing the monitor detail page (`reading 'length'`). Backend now normalizes `channel_ids` to `[]`, and the UI reads `(channel_ids ?? [])`.
- Empty check-result pages returned `items: null`, crashing the detail page (`reading 'finished_at'`). Handlers now return `[]` for empty result/incident/monitor lists and the UI guards with `?? []`.
- Mailpit published port did not work while the container was attached only to an internal Compose network on Docker Desktop; it now joins `internal` + `edge` like Jaeger/Prometheus.
- The Redis integration test now uses Redis DB 15 internally so a live worker sharing DB 0 cannot consume its test messages.
- Backend Go toolchain was pinned to 1.26.12 and runtime image to Alpine 3.25.1 after Trivy found fixable stdlib/musl HIGH findings; CI golangci-lint is v2.16.0.
- Compose host ports and browser API/WS URLs are now overridable (`WEB_PORT`, `API_PORT`, `PUBLIC_API_BASE`, ...) so the stack can run when 3000/8080 are occupied.

## Known limitations / next steps

- Optionally add OpenAPI response-schema validation tests to CI.
- Increase notification adapter test coverage (SMTP STARTTLS path, webhook SSRF transport) and add live Slack/Discord provider tests when credentials are available.
- Keep the CI Compose/E2E stack green and enforce the Trivy HIGH/CRITICAL gate (`trivy-action@0.36.0`, exit-code 1).
- Future roadmap (explicitly out of scope here): multi-region agents, multi-tenant RBAC/SSO, custom headers/secrets, TCP/DNS/browser checks, maintenance windows, aggregate retention tiers, GoBench integration.
