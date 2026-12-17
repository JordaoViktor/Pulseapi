# Security, Threat Model and Privacy

PulseAPI sends scheduled HTTP requests to user-supplied destinations. Server-side request forgery (SSRF) is therefore a primary design constraint, alongside authentication, secret handling and public-data minimization.

## Assets and trust boundaries

- **Owner account and sessions** — single-owner login protects dashboard/API operations and channel configuration.
- **Monitor targets** — user-provided URLs are untrusted input. Probe workers may not be used to reach internal networks, metadata services, databases or control planes.
- **Channel credentials** — SMTP recipients/prefix and Slack/Discord webhook URLs are encrypted at rest with AES-256-GCM. SMTP server host/port/credentials are operator environment configuration, not per-channel arbitrary input.
- **Public status page** — intentionally unauthenticated, therefore treated as a public projection containing only allowlisted fields.
- **Internal observability endpoints** — `/metrics` and worker metrics are internal; production deployment should not expose them publicly.

## SSRF controls (implemented and tested)

Implemented in `apps/backend/internal/ssrf` and `internal/probe`:

1. **URL validation**
   - Only `http` and `https`; maximum length 2048; rejects control characters, whitespace, backslashes, fragments and embedded credentials.
   - Hostname canonicalization (lowercase, trailing dot removed), strict hostname label validation, rejection of IPv6 zone identifiers (`%`), and rejection of ambiguous numeric host representations (`2130706433`, `0x7f000001`, `0177.0.0.1`, `127.1`, etc.).
   - IPv4-mapped IPv6 is unmapped to IPv4 before checks.
   - Ports 80 and 443 only by default. Non-standard ports are rejected unless the exact `host:port` appears in the explicit local demo allowlist.
2. **Resolution and address policy**
   - Every hostname is resolved via the policy resolver; all answers must be public/normal. Mixed public/private answers fail closed.
   - Blocked ranges include loopback, RFC1918 private, CGNAT `100.64/10`, link-local including `169.254.169.254`, unspecified, multicast, reserved, documentation (`192.0.2/24`, `198.51.100/24`, `203.0.113/24`, `2001:db8::/32`), benchmark (`198.18/15`), discard/ORCHID/NAT64/6to4/teredo ranges, unique-local (`fc00::/7`), link-local IPv6 (`fe80::/10`), AWS IMDSv6 (`fd00:ec2::254`), Alibaba metadata (`100.100.100.200` covered by CGNAT) and Azure wire/metadata (`168.63.129.16` and link-local). `IsGlobalUnicast` alone is not used.
3. **Pinned-IP dialing and revalidation**
   - The custom transport dialer (`Policy.DialContext`) splits `host:port`, re-validates the port/allowlist and resolves/validates the hostname again, then connects to the validated IP — never a second DNS lookup of the hostname. DNS rebinding between validation and dial is rejected (tested with a fake resolver).
   - The HTTP request keeps the original hostname so `Host` and TLS SNI/certificate verification remain correct. TLS 1.2+ is enforced; `InsecureSkipVerify` is never set. Tests may inject trust roots, never disable verification.
   - Each probe creates a fresh transport with proxies disabled (`Proxy: nil`), keep-alives disabled, compression disabled, bounded response headers (32KB), and no environment proxy/CONNECT tunneling. No connection pooling crosses probes/policy changes.
4. **Redirects**
   - Off by default. When enabled, maximum 3 hops; every hop is validated via the full URL/DNS policy and the transport revalidates the dial. Scheme/host/port/DNS changes are therefore checked. Credentials (`Authorization`, `Cookie`, etc.) are stripped on cross-origin hops (none are set by default).
5. **Timeouts and limits**
   - Probe context enforces the per-monitor total timeout; transport sets TLS handshake timeout and response header cap. Response bodies are never stored; at most 512 bytes are drained before closing. Only GET/HEAD without bodies are supported.
6. **Demo allowlist boundaries**
   - Local development may set `DEMO_ALLOWED_HOSTS=demo-targets:9100` (exact named host:port only; IP literals are rejected by config validation). Only private container-network ranges are additionally allowed for that exact host; loopback, link-local/metadata, multicast and unspecified remain blocked even in demo mode.
   - Other hosts (`postgres`, `redis`, arbitrary private hosts) remain blocked. Tests verify the demo exception rejects loopback/metadata and database ports.
   - `APP_ENV=production` rejects non-empty `DEMO_ALLOWED_HOSTS`, `ALLOW_TEST_INTERVALS=true`, non-HTTPS `PUBLIC_APP_URL` and `DATABASE_URL` with `sslmode=disable`. There is no global `DISABLE_SSRF` switch.

## Authentication, sessions and request protection

- Single-owner bootstrap from `ADMIN_EMAIL` / `ADMIN_PASSWORD`; placeholders and passwords shorter than 12 characters are rejected; no default password exists.
- Passwords hashed with Argon2id (64 MiB, t=2, p=2, 16-byte random salt). Login performs dummy verification for unknown emails to reduce timing differences and is rate limited (10 attempts/minute per direct client address; Gin trusted proxies disabled so `X-Forwarded-For` cannot spoof it).
- Opaque 256-bit session tokens stored only as SHA-256 hashes in PostgreSQL; cookie is `HttpOnly`, `SameSite=Lax`, `Path=/`, `Secure` when `PUBLIC_APP_URL` is HTTPS, expiry/revocation enforced. Expired/revoked sessions are rejected; cleanup runs periodically.
- Mutating API requests require `X-Requested-With: pulseapi` or an allowlisted `Origin`; the frontend sends the header. CORS allows only configured origins with credentials; preflight from disallowed origins is rejected. WebSocket upgrades require auth, enforce allowlisted Origin, cap client messages at 1KB, use ping/pong deadlines and bounded per-client send buffers with slow-client disconnection.
- Security headers on API responses: `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, restrictive CSP. Request bodies limited to 1MB; pagination limits and query windows capped. Parameterized SQL only. JSON binder errors and internal errors return stable safe error objects with a request ID, never stack traces/connection strings.

## Secrets and privacy

- Channel configs are encrypted with AES-256-GCM using a random 12-byte nonce; ciphertext and nonce are stored separately with a `key_version`. The encryption key comes from `ENCRYPTION_KEY_BASE64` (32 bytes) and is never logged. Configuration summaries show only type, recipient count and a masked webhook suffix. Delivery errors are generic and defensively redact URLs.
- SMTP channels only specify recipients and optional subject prefix; the SMTP host/port/credentials are operator-controlled environment settings, preventing arbitrary mail relay configuration through the API.
- Slack webhooks must be HTTPS on `hooks.slack.com/services/...`; Discord must be HTTPS on `discord.com`/`discordapp.com` `/api/webhooks/...`, with no query, fragment, credentials or custom port. Webhook requests use the SSRF-safe transport and reject redirects.
- Monitor URLs are owner-visible; the UI warns when query strings look sensitive, and request/trace logs omit query strings and never log credentials or webhook URLs. Raw response bodies/headers are not persisted. Probe errors are stored as bounded categories only.
- Public status pages expose only explicitly published labels, state, 24h aggregate availability/p50 latency, coarse bucket states and sanitized incidents (bounded cause categories and generic resolution summaries). URLs, internal monitor names, headers, raw errors, channel data and IDs are not included. Verified by an integration test asserting forbidden values are absent from the public payload.

## Container and operational hardening

- Multi-stage minimal images run as non-root users; API/worker use read-only root filesystems with tmpfs `/tmp` and `no-new-privileges` in Compose. Docker socket is not mounted. Published host ports bind to `127.0.0.1`; PostgreSQL/Redis stay on an internal Compose network.
- Resource/retention controls: bounded worker concurrency, 1 running probe per monitor, per-request timeouts, bounded query limits, response header cap, retention cleanup, bounded job/outbox/delivery attempts.
- Production checklist:
  - Put web and API behind a single HTTPS origin/reverse proxy; enable HSTS and real TLS at the edge.
  - Use PostgreSQL TLS (`sslmode=require` or stricter), dedicated credentials, backups and least privilege.
  - Use Redis with authentication/TLS and no public exposure if `QUEUE_DRIVER=redis`.
  - Egress-network the worker: deny private/metadata networks at the network layer as defense in depth (the app policy is primary).
  - Do not expose `/metrics` or worker metrics publicly; protect Prometheus/Grafana/Jaeger/Mailpit.
  - Rotate `ENCRYPTION_KEY_BASE64`: set the new key in `.env`, run `OLD_ENCRYPTION_KEY_BASE64=<old> make rotate-key` (accepts comma-separated previous keys, skips configs already on the new key, bumps `key_version`, fails closed on undecryptable rows), then restart `api`/`worker` so they encrypt and decrypt with the new key.

## Residual risks and accepted limitations

- Single-owner deployment only; no RBAC/SSO/multi-tenant isolation, so the app must not be marketed as a multi-tenant secure SaaS.
- In-memory login rate limiting is per API process; use edge rate limiting for multi-replica deployments. Manual-check/test-alert cooldowns are database-backed.
- Notifications are at-least-once: duplicated emails/webhook posts are possible after a crash between external delivery and DB persistence. Exactly-once delivery is not promised.
- Realtime Pub/Sub/NOTIFY events can be lost during listener downtime; clients refetch via REST/polling. They are not durable audit records.
- Public status bucket thresholds are coarse (`operational` = zero failed checks, `degraded` = partial failures, `down` = zero successes) and intentionally reveal limited detail.
- TLS expiry warnings depend on scheduled HTTPS checks; HTTP-only monitors and non-scheduled manual checks do not produce TLS warnings.
- Slack/Discord delivery is validated with mocked HTTP providers and URL allowlists, not live provider accounts. Container scans cover PulseAPI images, not the third-party observability images.
