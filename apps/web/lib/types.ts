export type WindowKey = "1h" | "24h" | "7d" | "30d";

export type MonitorState = "pending" | "operational" | "degraded" | "down" | "paused";

export interface Monitor {
  id: string;
  name: string;
  url: string;
  method: "GET" | "HEAD";
  interval_seconds: number;
  timeout_ms: number;
  expected_status_min: number;
  expected_status_max: number;
  enabled: boolean;
  next_check_at: string;
  config_version: number;
  state: MonitorState;
  failure_streak: number;
  success_streak: number;
  failure_threshold: number;
  recovery_threshold: number;
  tls_warn_days: number;
  tls_not_after?: string | null;
  follow_redirects: boolean;
  last_checked_at?: string | null;
  created_at: string;
  updated_at: string;
  channel_ids: string[];
}

export interface CheckResult {
  id: string;
  job_id: string;
  monitor_id: string;
  source: "scheduled" | "manual";
  scheduled_at: string;
  started_at: string;
  finished_at: string;
  latency_ms: number;
  http_status: number | null;
  success: boolean;
  error_code: string | null;
  tls_not_after?: string | null;
  dns_ms?: number | null;
  connect_ms?: number | null;
  tls_ms?: number | null;
  ttfb_ms?: number | null;
}

export interface MetricsBucket {
  start: string;
  completed: number;
  success: number;
  failed: number;
  availability: number | null;
  avg_latency_ms: number | null;
  p95_latency_ms: number | null;
}

export interface MetricsResponse {
  window: WindowKey;
  from: string;
  to: string;
  no_data: boolean;
  completed: number;
  successful: number;
  failed: number;
  availability: number | null;
  latency_mean_ms: number | null;
  latency_p50_ms: number | null;
  latency_p95_ms: number | null;
  expected_checks: number;
  coverage: number | null;
  missed_checks: number;
  error_categories: Record<string, number>;
  buckets: MetricsBucket[];
  monitor_id: string;
  monitor_state: MonitorState;
  interval_seconds: number;
  tls_not_after?: string | null;
  last_checked_at?: string | null;
  manual_excluded: boolean;
}

export interface RecentEvent {
  monitor_id: string;
  monitor_name: string;
  source: string;
  scheduled_at: string;
  finished_at: string;
  latency_ms: number;
  http_status: number | null;
  success: boolean;
  error_code: string | null;
}

export interface OverviewResponse {
  window: WindowKey;
  from: string;
  to: string;
  no_data: boolean;
  completed: number;
  successful: number;
  failed: number;
  availability: number | null;
  latency_mean_ms: number | null;
  latency_p50_ms: number | null;
  latency_p95_ms: number | null;
  expected_checks: number;
  coverage: number | null;
  missed_checks: number;
  error_categories: Record<string, number>;
  buckets: MetricsBucket[];
  counts: { total: number; by_state: Record<string, number> };
  enabled_monitors: number;
  active_incidents: number;
  recent_incidents: IncidentView[];
  recent_events: RecentEvent[];
}

export interface IncidentView {
  id: string;
  monitor_id: string;
  monitor_name: string;
  opened_at: string;
  resolved_at: string | null;
  duration_seconds: number | null;
  opening_reason: string;
  resolution_reason: string | null;
  last_failure_at: string;
}

export interface Delivery {
  id: string;
  incident_id?: string | null;
  channel_id: string;
  channel_name?: string;
  channel_type?: string;
  event_type: string;
  status: "pending" | "sent" | "failed" | "dead" | string;
  attempts: number;
  last_error?: string | null;
  sent_at?: string | null;
  created_at: string;
}

export interface IncidentDetailResponse {
  incident: IncidentView;
  deliveries: Delivery[];
}

export interface Channel {
  id: string;
  type: "smtp" | "slack" | "discord";
  name: string;
  enabled: boolean;
  summary: string;
  created_at: string;
  updated_at: string;
}

export interface ChannelConfig {
  to?: string[];
  subject_prefix?: string;
  webhook_url?: string;
}

export interface StatusPageView {
  slug: string;
  title: string;
  enabled: boolean;
  monitors: { monitor_id: string; label: string }[];
  updated_at?: string;
}

export interface PublicBucket {
  start: string;
  state: string;
  availability: number | null;
}

export interface PublicMonitorStatus {
  label: string;
  state: string;
  availability: number | null;
  latency_p50_ms: number | null;
  last_checked_at?: string | null;
  uptime_buckets: PublicBucket[];
}

export interface PublicIncident {
  monitor_label: string;
  opened_at: string;
  resolved_at: string | null;
  duration_seconds: number | null;
  cause_category: string;
  summary: string;
}

export interface PublicStatus {
  slug: string;
  title: string;
  generated_at: string;
  window: string;
  monitors: PublicMonitorStatus[];
  incidents: PublicIncident[];
}

export interface SessionUser {
  id: string;
  email: string;
}
