# ADR 0002 — SSRF-safe prober design

## Status
Accepted

## Context
Monitors can point at arbitrary URLs supplied through the API. A naive `http.Client` lets a user target loopback, private networks, cloud metadata endpoints, alternate IP encodings, or exploit DNS rebinding and redirects. Security cannot depend on a single upfront URL string check.

## Decision
- Validate URL syntax/canonicalization first (`http`/`https` only, no credentials/fragments/zone IDs/ambiguous numeric hosts, allowlisted ports).
- Resolve every hostname and validate every returned IP against special-use ranges; fail closed on mixed public/private answers and IPv4-mapped IPv6.
- Use a custom `http.Transport` with `Proxy: nil`, keep-alives/proxies disabled, strict timeouts/header cap, TLS >= 1.2 and no insecure skip verify. The custom `DialContext` re-validates host/port and resolves/validates addresses, then dials the validated IP while preserving the original URL hostname for `Host`/SNI.
- Redirects are off by default; when enabled every hop is validated (max 3) and the dialer validates again. Credentials are stripped cross-origin.
- The only exception is an explicit exact `host:port` demo allowlist for named synthetic targets; it still blocks loopback/link-local/metadata and cannot be enabled in production startup.

## Consequences
- Each probe builds a fresh transport, trading a small amount of connection reuse for simpler correctness and policy isolation.
- Some legitimate private/internal target monitoring is intentionally unsupported; that is out of scope for this product.
- Tests cover URL/IP bypass tables, IPv4-mapped IPv6, metadata hosts, mixed DNS answers, DNS rebinding at dial time, redirect blocking and explicit demo boundaries.
