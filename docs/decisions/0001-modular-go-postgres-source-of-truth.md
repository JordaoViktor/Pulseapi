# ADR 0001 — Modular Go processes with PostgreSQL as source of truth

## Status
Accepted

## Context
PulseAPI needs reliable scheduled HTTP checks, incident transitions, alert delivery and a dashboard, with a zero-cost local stack. A fleet of microservices would add operational overhead without product benefit at this scale.

## Decision
- One Go module with separate `api` and `worker` entrypoints and `migrate`/`demo-targets` tools. The worker process runs scheduler, probe pool, outbox dispatcher, notification delivery, lease recovery and retention cleanup with configurable concurrency.
- PostgreSQL is the durable source of truth for all state. Jobs, leases/fencing tokens, results, incidents, outbox events and deliveries are persisted transactionally.
- Redis is an optional rebuildable accelerator (`QUEUE_DRIVER=redis`): Streams dispatch persisted job IDs, cache stores short-lived aggregates, Pub/Sub distributes realtime events. A reconciliation loop re-dispatches missing work from PostgreSQL; `QUEUE_DRIVER=postgres` runs the same flow without Redis.
- The frontend is a Next.js App Router app calling `/api/v1` and a same-context WebSocket; it never talks directly to PostgreSQL or Redis.

## Consequences
- Straightforward local deployment with only PostgreSQL required; Redis and observability add capability without becoming correctness dependencies.
- Job claiming uses `FOR UPDATE SKIP LOCKED` and expiring leases; duplicate queue messages are harmless because the DB lease/result uniqueness is authoritative.
- Realtime delivery is best-effort; clients must resynchronize through REST/polling, which the frontend does on reconnect/fallback.
