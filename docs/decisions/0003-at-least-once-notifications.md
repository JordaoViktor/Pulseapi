# ADR 0003 — At-least-once notifications with a transactional outbox

## Status
Accepted

## Context
Alerts must fire on incident opening/recovery (not every failed check), survive process crashes and provider outages, avoid duplicate logical alerts, and never block probe result persistence.

## Decision
- Insert `outbox_events` in the same transaction as the check result, incident/streak update and dedupe key (`incident.opened:<id>`, `incident.resolved:<id>`, `tls.expiring:<monitor>:<cert>:<threshold>`, `channel.test:<uuid>`).
- A separate outbox dispatcher leases events, expands enabled bound channels into `notification_deliveries` with unique `(dedupe_key, channel_id)`, and marks events done. Crash/retry is idempotent because duplicate inserts are ignored.
- Delivery workers lease due deliveries, decrypt configs with AES-GCM, send via SMTP or allowlisted HTTPS webhooks, and record `sent`, `pending` with exponential backoff/Retry-After, `failed` for permanent errors, or `dead` after 5 attempts. Errors stored/displayed are generic and redacted.
- A crash after external delivery but before marking sent may produce a duplicate external message; this is documented and accepted. Exactly-once delivery cannot be guaranteed over SMTP/webhooks.

## Consequences
- Probe latency and DB transactions are never blocked by external providers.
- Delivery history and retry state are observable in the API/UI.
- Unique event/channel keys provide best-effort deduplication for incident transitions and TLS warnings while still allowing a new certificate to generate a fresh reminder.
