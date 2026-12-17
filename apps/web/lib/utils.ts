import { clsx, type ClassValue } from "clsx";
import { twMerge } from "tailwind-merge";

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}

export function formatDateTime(iso?: string | null): string {
  if (!iso) return "—";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "—";
  return new Intl.DateTimeFormat(undefined, {
    year: "numeric",
    month: "short",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  }).format(date);
}

export function formatTimeShort(iso?: string | null): string {
  if (!iso) return "—";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "—";
  return new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit", second: "2-digit" }).format(date);
}

export function formatRelative(iso?: string | null, now = Date.now()): string {
  if (!iso) return "never";
  const then = new Date(iso).getTime();
  if (Number.isNaN(then)) return "never";
  const diff = Math.max(0, now - then);
  const s = Math.floor(diff / 1000);
  if (s < 60) return `${s}s ago`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m ago`;
  const h = Math.floor(m / 60);
  if (h < 24) return `${h}h ago`;
  const d = Math.floor(h / 24);
  return `${d}d ago`;
}

export function formatDuration(seconds?: number | null): string {
  if (seconds === null || seconds === undefined) return "Ongoing";
  if (seconds < 60) return `${Math.max(0, Math.round(seconds))}s`;
  const m = Math.floor(seconds / 60);
  const s = Math.round(seconds % 60);
  if (m < 60) return `${m}m ${s}s`;
  const h = Math.floor(m / 60);
  const mm = m % 60;
  if (h < 24) return `${h}h ${mm}m`;
  const d = Math.floor(h / 24);
  return `${d}d ${h % 24}h`;
}

export function formatMs(ms?: number | null): string {
  if (ms === null || ms === undefined) return "N/A";
  if (ms >= 1000) return `${(ms / 1000).toFixed(2)} s`;
  return `${Math.round(ms)} ms`;
}

export function formatPercent(value?: number | null, digits = 2): string {
  if (value === null || value === undefined) return "N/A";
  return `${(value * 100).toFixed(digits)}%`;
}

export function formatDate(iso?: string | null): string {
  if (!iso) return "—";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "—";
  return new Intl.DateTimeFormat(undefined, { year: "numeric", month: "short", day: "2-digit" }).format(date);
}

export interface StateMeta {
  label: string;
  tone: "success" | "warning" | "danger" | "muted" | "primary" | "neutral";
  description: string;
}

export function stateMeta(state: string): StateMeta {
  switch (state) {
    case "operational":
      return { label: "Operational", tone: "success", description: "Recent checks are succeeding." };
    case "degraded":
      return { label: "Degraded", tone: "warning", description: "Some checks are failing below the incident threshold." };
    case "down":
      return { label: "Down", tone: "danger", description: "Incident threshold reached or an incident is open." };
    case "paused":
      return { label: "Paused", tone: "muted", description: "Checks are suspended." };
    case "pending":
      return { label: "Pending", tone: "neutral", description: "Waiting for the first scheduled check." };
    case "no_data":
      return { label: "No data", tone: "neutral", description: "No completed checks in this period." };
    default:
      return { label: state, tone: "neutral", description: "" };
  }
}

export function errorCategoryLabel(code?: string | null): string {
  switch (code) {
    case "dns":
      return "DNS failure";
    case "timeout":
      return "Timeout";
    case "network":
      return "Network error";
    case "tls":
      return "TLS failure";
    case "unexpected_status":
      return "Unexpected status";
    case "rejected_target":
      return "Blocked target";
    case "internal":
      return "Internal processing error";
    case "failure":
    case "threshold_reached":
    case "availability":
      return "Availability failure";
    case "other":
      return "Other";
    case null:
    case undefined:
    case "":
      return "—";
    default:
      return code.replaceAll("_", " ");
  }
}

export function deliveryStatusLabel(status: string): string {
  switch (status) {
    case "sent":
      return "Sent";
    case "pending":
      return "Pending";
    case "failed":
      return "Failed (permanent)";
    case "dead":
      return "Dead (retries exhausted)";
    default:
      return status;
  }
}

export function hasSensitiveQuery(url: string): boolean {
  try {
    const parsed = new URL(url);
    const keys = [...parsed.searchParams.keys()].map((k) => k.toLowerCase());
    return keys.some((k) => /(token|key|secret|password|signature|auth)/.test(k));
  } catch {
    return false;
  }
}

export function maskURL(url: string): string {
  try {
    const parsed = new URL(url);
    return `${parsed.protocol}//${parsed.host}${parsed.pathname}`;
  } catch {
    return url;
  }
}

export function summarizeErrors(categories: Record<string, number>): string {
  const entries = Object.entries(categories).filter(([, n]) => n > 0);
  if (entries.length === 0) return "No failures";
  return entries
    .sort((a, b) => b[1] - a[1])
    .map(([k, n]) => `${errorCategoryLabel(k)}: ${n}`)
    .join(", ");
}
