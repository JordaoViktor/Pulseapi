-- +goose Up
CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE users (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email text NOT NULL UNIQUE,
    password_hash text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE sessions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    token_hash text NOT NULL UNIQUE,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sessions_user_id_idx ON sessions(user_id);
CREATE INDEX sessions_expires_at_idx ON sessions(expires_at);

CREATE TABLE monitors (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL,
    url text NOT NULL,
    method text NOT NULL DEFAULT 'GET' CHECK (method IN ('GET', 'HEAD')),
    interval_seconds integer NOT NULL CHECK (interval_seconds >= 1),
    timeout_ms integer NOT NULL CHECK (timeout_ms > 0),
    expected_status_min integer NOT NULL DEFAULT 200 CHECK (expected_status_min BETWEEN 100 AND 599),
    expected_status_max integer NOT NULL DEFAULT 299 CHECK (expected_status_max BETWEEN 100 AND 599),
    enabled boolean NOT NULL DEFAULT true,
    next_check_at timestamptz NOT NULL DEFAULT now(),
    config_version integer NOT NULL DEFAULT 1,
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'operational', 'degraded', 'down', 'paused')),
    failure_streak integer NOT NULL DEFAULT 0 CHECK (failure_streak >= 0),
    success_streak integer NOT NULL DEFAULT 0 CHECK (success_streak >= 0),
    failure_threshold integer NOT NULL DEFAULT 3 CHECK (failure_threshold >= 1),
    recovery_threshold integer NOT NULL DEFAULT 2 CHECK (recovery_threshold >= 1),
    tls_warn_days integer NOT NULL DEFAULT 14 CHECK (tls_warn_days >= 0),
    tls_not_after timestamptz,
    tls_warned_for timestamptz,
    follow_redirects boolean NOT NULL DEFAULT false,
    last_checked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (timeout_ms < interval_seconds * 1000),
    CHECK (expected_status_min <= expected_status_max)
);
CREATE INDEX monitors_due_idx ON monitors(enabled, next_check_at) WHERE enabled;
CREATE INDEX monitors_state_idx ON monitors(state);

CREATE TABLE check_jobs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    monitor_id uuid NOT NULL REFERENCES monitors(id) ON DELETE CASCADE,
    scheduled_at timestamptz NOT NULL,
    source text NOT NULL DEFAULT 'scheduled' CHECK (source IN ('scheduled', 'manual')),
    config_version integer NOT NULL,
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'running', 'succeeded', 'failed', 'dead', 'cancelled', 'stale')),
    attempts integer NOT NULL DEFAULT 0,
    max_attempts integer NOT NULL DEFAULT 3,
    lease_owner text,
    lease_token uuid,
    lease_expires_at timestamptz,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    dispatched_at timestamptz,
    last_error text,
    trace_parent text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX check_jobs_scheduled_slot_uniq ON check_jobs(monitor_id, config_version, scheduled_at) WHERE source = 'scheduled';
CREATE INDEX check_jobs_due_idx ON check_jobs(state, next_attempt_at);
CREATE INDEX check_jobs_lease_expiry_idx ON check_jobs(lease_expires_at) WHERE state = 'running';
CREATE INDEX check_jobs_monitor_manual_idx ON check_jobs(monitor_id, created_at DESC) WHERE source = 'manual';
CREATE UNIQUE INDEX check_jobs_one_running_per_monitor ON check_jobs(monitor_id) WHERE state = 'running';
CREATE INDEX check_jobs_undispatched_idx ON check_jobs(state, next_attempt_at) WHERE state = 'pending';

CREATE TABLE check_results (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    job_id uuid NOT NULL UNIQUE REFERENCES check_jobs(id) ON DELETE CASCADE,
    monitor_id uuid NOT NULL REFERENCES monitors(id) ON DELETE CASCADE,
    source text NOT NULL CHECK (source IN ('scheduled', 'manual')),
    scheduled_at timestamptz NOT NULL,
    started_at timestamptz NOT NULL,
    finished_at timestamptz NOT NULL,
    latency_ms integer NOT NULL CHECK (latency_ms >= 0),
    http_status integer,
    success boolean NOT NULL,
    error_code text,
    tls_not_after timestamptz,
    dns_ms integer,
    connect_ms integer,
    tls_ms integer,
    ttfb_ms integer,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX check_results_monitor_window_idx ON check_results(monitor_id, scheduled_at DESC);
CREATE INDEX check_results_monitor_source_window_idx ON check_results(monitor_id, source, scheduled_at DESC);
CREATE INDEX check_results_created_at_idx ON check_results(created_at);

CREATE TABLE incidents (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    monitor_id uuid NOT NULL REFERENCES monitors(id) ON DELETE CASCADE,
    opened_at timestamptz NOT NULL,
    resolved_at timestamptz,
    opening_reason text NOT NULL,
    resolution_reason text,
    last_failure_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX incidents_one_open_per_monitor ON incidents(monitor_id) WHERE resolved_at IS NULL;
CREATE INDEX incidents_monitor_opened_idx ON incidents(monitor_id, opened_at DESC);
CREATE INDEX incidents_opened_idx ON incidents(opened_at DESC);

CREATE TABLE notification_channels (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    type text NOT NULL CHECK (type IN ('smtp', 'slack', 'discord')),
    name text NOT NULL,
    config_ciphertext bytea NOT NULL,
    config_nonce bytea NOT NULL,
    key_version integer NOT NULL DEFAULT 1,
    enabled boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE monitor_channels (
    monitor_id uuid NOT NULL REFERENCES monitors(id) ON DELETE CASCADE,
    channel_id uuid NOT NULL REFERENCES notification_channels(id) ON DELETE CASCADE,
    PRIMARY KEY (monitor_id, channel_id)
);

CREATE TABLE outbox_events (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    type text NOT NULL,
    payload jsonb NOT NULL DEFAULT '{}'::jsonb,
    dedupe_key text NOT NULL UNIQUE,
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'processing', 'done', 'failed', 'dead')),
    attempts integer NOT NULL DEFAULT 0,
    available_at timestamptz NOT NULL DEFAULT now(),
    lease_owner text,
    lease_token uuid,
    lease_expires_at timestamptz,
    last_error text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX outbox_due_idx ON outbox_events(state, available_at);
CREATE INDEX outbox_lease_expiry_idx ON outbox_events(lease_expires_at) WHERE state = 'processing';

CREATE TABLE notification_deliveries (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    outbox_event_id uuid NOT NULL REFERENCES outbox_events(id) ON DELETE CASCADE,
    incident_id uuid REFERENCES incidents(id) ON DELETE SET NULL,
    channel_id uuid NOT NULL REFERENCES notification_channels(id) ON DELETE CASCADE,
    event_type text NOT NULL,
    dedupe_key text NOT NULL,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'sent', 'failed', 'dead')),
    attempts integer NOT NULL DEFAULT 0,
    last_error text,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    sent_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (dedupe_key, channel_id)
);
CREATE INDEX deliveries_due_idx ON notification_deliveries(status, next_attempt_at);
CREATE INDEX deliveries_incident_idx ON notification_deliveries(incident_id);

CREATE TABLE public_status_pages (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    slug text NOT NULL UNIQUE,
    title text NOT NULL DEFAULT 'Service Status',
    enabled boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE public_status_monitors (
    page_id uuid NOT NULL REFERENCES public_status_pages(id) ON DELETE CASCADE,
    monitor_id uuid NOT NULL REFERENCES monitors(id) ON DELETE CASCADE,
    label text NOT NULL,
    PRIMARY KEY (page_id, monitor_id)
);

-- +goose Down
DROP TABLE IF EXISTS public_status_monitors;
DROP TABLE IF EXISTS public_status_pages;
DROP TABLE IF EXISTS notification_deliveries;
DROP TABLE IF EXISTS outbox_events;
DROP TABLE IF EXISTS monitor_channels;
DROP TABLE IF EXISTS notification_channels;
DROP TABLE IF EXISTS incidents;
DROP TABLE IF EXISTS check_results;
DROP TABLE IF EXISTS check_jobs;
DROP TABLE IF EXISTS monitors;
DROP TABLE IF EXISTS sessions;
DROP TABLE IF EXISTS users;
