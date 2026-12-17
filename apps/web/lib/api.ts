import type {
  Channel,
  ChannelConfig,
  CheckResult,
  Delivery,
  IncidentDetailResponse,
  IncidentView,
  MetricsResponse,
  Monitor,
  OverviewResponse,
  PublicStatus,
  SessionUser,
  StatusPageView,
  WindowKey,
} from "./types";

export const API_BASE = (process.env.NEXT_PUBLIC_API_BASE ?? "http://localhost:8080").replace(/\/$/, "");

export function apiURL(path: string): string {
  return `${API_BASE}${path}`;
}

export function wsURL(): string {
  const configured = process.env.NEXT_PUBLIC_WS_BASE;
  if (configured) return `${configured.replace(/\/$/, "")}/api/v1/ws`;
  if (!API_BASE && typeof window !== "undefined") {
    const proto = window.location.protocol === "https:" ? "wss:" : "ws:";
    return `${proto}//${window.location.host}/api/v1/ws`;
  }
  const base = API_BASE || "http://localhost:8080";
  return `${base.replace(/^http/, "ws")}/api/v1/ws`;
}

export class ApiError extends Error {
  status: number;
  code: string;
  fields?: Record<string, string>;
  requestId?: string;

  constructor(status: number, code: string, message: string, fields?: Record<string, string>, requestId?: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.fields = fields;
    this.requestId = requestId;
  }
}

export async function apiFetch<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  headers.set("X-Requested-With", "pulseapi");
  if (init.body && !headers.has("Content-Type")) {
    headers.set("Content-Type", "application/json");
  }
  let response: Response;
  try {
    response = await fetch(apiURL(path), {
      ...init,
      headers,
      credentials: "include",
      cache: "no-store",
    });
  } catch {
    throw new ApiError(0, "network_error", "Unable to reach the PulseAPI service.");
  }
  if (response.status === 204) {
    return undefined as T;
  }
  let payload: unknown = null;
  const text = await response.text();
  if (text) {
    try {
      payload = JSON.parse(text);
    } catch {
      payload = null;
    }
  }
  if (!response.ok) {
    const err = (payload ?? {}) as {
      code?: string;
      message?: string;
      fields?: Record<string, string>;
      request_id?: string;
    };
    throw new ApiError(
      response.status,
      err.code ?? "request_failed",
      err.message ?? `Request failed with status ${response.status}.`,
      err.fields,
      err.request_id,
    );
  }
  return payload as T;
}

function jsonBody(body: unknown): RequestInit {
  return { body: JSON.stringify(body) };
}

export const api = {
  getSession: () => apiFetch<{ user: SessionUser }>("/api/v1/session"),
  login: (email: string, password: string) =>
    apiFetch<{ user: SessionUser }>("/api/v1/session", { method: "POST", ...jsonBody({ email, password }) }),
  logout: () => apiFetch<void>("/api/v1/session", { method: "DELETE" }),

  listMonitors: (params: { search?: string; state?: string } = {}) => {
    const q = new URLSearchParams();
    if (params.search) q.set("search", params.search);
    if (params.state) q.set("state", params.state);
    const qs = q.toString();
    return apiFetch<{ items: Monitor[]; count: number }>(`/api/v1/monitors${qs ? `?${qs}` : ""}`);
  },
  getMonitor: (id: string) => apiFetch<Monitor>(`/api/v1/monitors/${id}`),
  createMonitor: (body: Record<string, unknown>) =>
    apiFetch<Monitor>("/api/v1/monitors", { method: "POST", ...jsonBody(body) }),
  updateMonitor: (id: string, body: Record<string, unknown>) =>
    apiFetch<Monitor>(`/api/v1/monitors/${id}`, { method: "PATCH", ...jsonBody(body) }),
  deleteMonitor: (id: string) => apiFetch<void>(`/api/v1/monitors/${id}`, { method: "DELETE" }),
  pauseMonitor: (id: string) => apiFetch<Monitor>(`/api/v1/monitors/${id}/pause`, { method: "POST" }),
  resumeMonitor: (id: string) => apiFetch<Monitor>(`/api/v1/monitors/${id}/resume`, { method: "POST" }),
  manualCheck: (id: string) =>
    apiFetch<{ job_id: string; status: string }>(`/api/v1/monitors/${id}/checks`, { method: "POST" }),
  listChecks: (id: string, cursor?: string, limit = 50) => {
    const q = new URLSearchParams({ limit: String(limit) });
    if (cursor) q.set("cursor", cursor);
    return apiFetch<{ items: CheckResult[]; next_cursor: string }>(`/api/v1/monitors/${id}/checks?${q.toString()}`);
  },
  getMonitorMetrics: (id: string, window: WindowKey) =>
    apiFetch<MetricsResponse>(`/api/v1/monitors/${id}/metrics?window=${window}`),
  getOverview: (window: WindowKey) => apiFetch<OverviewResponse>(`/api/v1/overview?window=${window}`),

  listIncidents: (params: { state?: string; monitor_id?: string; cursor?: string; limit?: number } = {}) => {
    const q = new URLSearchParams();
    if (params.state) q.set("state", params.state);
    if (params.monitor_id) q.set("monitor_id", params.monitor_id);
    if (params.cursor) q.set("cursor", params.cursor);
    if (params.limit) q.set("limit", String(params.limit));
    const qs = q.toString();
    return apiFetch<{ items: IncidentView[]; next_cursor: string }>(`/api/v1/incidents${qs ? `?${qs}` : ""}`);
  },
  getIncident: (id: string) => apiFetch<IncidentDetailResponse>(`/api/v1/incidents/${id}`),

  listChannels: () => apiFetch<{ items: Channel[] }>("/api/v1/channels"),
  createChannel: (body: { type: string; name: string; enabled?: boolean; config: ChannelConfig }) =>
    apiFetch<Channel>("/api/v1/channels", { method: "POST", ...jsonBody(body) }),
  updateChannel: (id: string, body: Record<string, unknown>) =>
    apiFetch<Channel>(`/api/v1/channels/${id}`, { method: "PATCH", ...jsonBody(body) }),
  deleteChannel: (id: string) => apiFetch<void>(`/api/v1/channels/${id}`, { method: "DELETE" }),
  testChannel: (id: string) =>
    apiFetch<{ outbox_event_id: string; status: string }>(`/api/v1/channels/${id}/test`, { method: "POST" }),
  listDeliveries: (limit = 50) => apiFetch<{ items: Delivery[] }>(`/api/v1/deliveries?limit=${limit}`),

  getStatusPage: () => apiFetch<StatusPageView>("/api/v1/status-page"),
  updateStatusPage: (body: Record<string, unknown>) =>
    apiFetch<StatusPageView>("/api/v1/status-page", { method: "PATCH", ...jsonBody(body) }),
  getPublicStatus: (slug: string) => apiFetch<PublicStatus>(`/api/v1/public/status/${encodeURIComponent(slug)}`),
};
