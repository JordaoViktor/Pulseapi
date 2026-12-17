"use client";

import * as React from "react";
import { useParams } from "next/navigation";
import { Activity, AlertTriangle, CheckCircle2, CircleDashed, Moon, RefreshCw, Sun, XCircle } from "lucide-react";
import { ApiError } from "@/lib/api";
import { usePublicStatus } from "@/hooks/use-api";
import { useTheme } from "@/components/theme-provider";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { StateBadge } from "@/components/state-badge";
import { ErrorState, LoadingState } from "@/components/states";
import {
  errorCategoryLabel,
  formatDateTime,
  formatDuration,
  formatMs,
  formatPercent,
  formatRelative,
  stateMeta,
} from "@/lib/utils";
import type { PublicBucket, PublicMonitorStatus } from "@/lib/types";

function bucketClass(bucket: PublicBucket): string {
  switch (bucket.state) {
    case "operational":
      return "bg-success";
    case "degraded":
      return "bg-warning";
    case "down":
      return "bg-destructive";
    default:
      return "bg-muted";
  }
}

function PublicMonitorCard({ monitor }: { monitor: PublicMonitorStatus }) {
  const counts = monitor.uptime_buckets.reduce(
    (acc, b) => {
      acc[b.state] = (acc[b.state] ?? 0) + 1;
      return acc;
    },
    {} as Record<string, number>,
  );
  const summary = `${monitor.label}: ${counts.operational ?? 0} operational, ${counts.degraded ?? 0} degraded, ${counts.down ?? 0} down, ${counts.no_data ?? 0} periods without data over the last 24 hours.`;
  return (
    <Card>
      <CardHeader className="flex flex-row items-start justify-between gap-3 space-y-0">
        <div className="min-w-0">
          <CardTitle className="truncate">{monitor.label}</CardTitle>
          <CardDescription title={formatDateTime(monitor.last_checked_at)}>
            Last checked {formatRelative(monitor.last_checked_at)}
          </CardDescription>
        </div>
        <StateBadge state={monitor.state} />
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="flex flex-wrap gap-x-6 gap-y-1 text-sm">
          <span>
            <span className="text-muted-foreground">24h availability: </span>
            <span className="font-medium">{formatPercent(monitor.availability)}</span>
          </span>
          <span>
            <span className="text-muted-foreground">p50 latency: </span>
            <span className="font-medium">{formatMs(monitor.latency_p50_ms)}</span>
          </span>
        </div>
        <div className="flex h-8 w-full items-stretch gap-0.5 overflow-hidden rounded-md" role="img" aria-label={summary}>
          {monitor.uptime_buckets.map((b) => (
            <div
              key={b.start}
              className={`min-w-[2px] flex-1 rounded-[2px] ${bucketClass(b)}`}
              title={`${formatDateTime(b.start)} — ${stateMeta(b.state).label}${b.availability !== null ? `, availability ${formatPercent(b.availability)}` : ""}`}
            />
          ))}
        </div>
        <div className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground">
          <span className="inline-flex items-center gap-1.5"><span className="h-2.5 w-2.5 rounded-sm bg-success" aria-hidden="true" /> Operational</span>
          <span className="inline-flex items-center gap-1.5"><span className="h-2.5 w-2.5 rounded-sm bg-warning" aria-hidden="true" /> Degraded</span>
          <span className="inline-flex items-center gap-1.5"><span className="h-2.5 w-2.5 rounded-sm bg-destructive" aria-hidden="true" /> Down</span>
          <span className="inline-flex items-center gap-1.5"><span className="h-2.5 w-2.5 rounded-sm bg-muted ring-1 ring-border" aria-hidden="true" /> No data</span>
        </div>
        <p className="sr-only">{summary}</p>
      </CardContent>
    </Card>
  );
}

export default function PublicStatusPage() {
  const params = useParams<{ slug: string }>();
  const slug = params.slug;
  const { theme, toggleTheme } = useTheme();
  const query = usePublicStatus(slug);

  const overall = React.useMemo(() => {
    const monitors = query.data?.monitors ?? [];
    if (monitors.length === 0) return { label: "No published monitors", tone: "muted" as const, Icon: CircleDashed };
    if (monitors.some((m) => m.state === "down")) return { label: "Service disruption", tone: "danger" as const, Icon: XCircle };
    if (monitors.some((m) => m.state === "degraded")) return { label: "Degraded performance", tone: "warning" as const, Icon: AlertTriangle };
    if (monitors.every((m) => m.state === "operational")) return { label: "All systems operational", tone: "success" as const, Icon: CheckCircle2 };
    return { label: "Status updates pending", tone: "muted" as const, Icon: RefreshCw };
  }, [query.data]);

  return (
    <div className="min-h-screen bg-background">
      <header className="border-b bg-card">
        <div className="mx-auto flex max-w-4xl items-center justify-between px-4 py-4">
          <div className="flex items-center gap-2">
            <Activity className="h-5 w-5 text-primary" aria-hidden="true" />
            <span className="font-semibold">PulseAPI Status</span>
          </div>
          <Button variant="ghost" size="icon" onClick={toggleTheme} aria-label={theme === "dark" ? "Switch to light mode" : "Switch to dark mode"}>
            {theme === "dark" ? <Sun className="h-4 w-4" /> : <Moon className="h-4 w-4" />}
          </Button>
        </div>
      </header>
      <main className="mx-auto max-w-4xl space-y-6 px-4 py-8">
        {query.isLoading ? (
          <LoadingState label="Loading status…" />
        ) : query.isError ? (
          query.error instanceof ApiError && query.error.status === 404 ? (
            <Card>
              <CardHeader>
                <CardTitle>Status page not found</CardTitle>
                <CardDescription>This public status page does not exist or is not currently published.</CardDescription>
              </CardHeader>
            </Card>
          ) : (
            <ErrorState error={query.error} onRetry={() => void query.refetch()} />
          )
        ) : query.data ? (
          <>
            <div className="space-y-1">
              <h1 className="text-2xl font-semibold tracking-tight">{query.data.title}</h1>
              <p className="text-sm text-muted-foreground">
                Public, sanitized status. Auto-refreshes every 15 seconds. Generated {formatDateTime(query.data.generated_at)}.
              </p>
            </div>
            <div className="flex items-center gap-3 rounded-lg border bg-card p-4">
              <overall.Icon className="h-6 w-6" aria-hidden="true" />
              <div>
                <p className="text-base font-semibold">{overall.label}</p>
                <p className="text-xs text-muted-foreground">
                  {query.data.monitors.length} published monitor{query.data.monitors.length === 1 ? "" : "s"} · window {query.data.window}
                </p>
              </div>
            </div>
            {query.data.monitors.length === 0 ? (
              <Card>
                <CardContent className="p-6 text-sm text-muted-foreground">No monitors are currently published on this status page.</CardContent>
              </Card>
            ) : (
              <div className="space-y-4">
                {query.data.monitors.map((m) => (
                  <PublicMonitorCard key={m.label} monitor={m} />
                ))}
              </div>
            )}
            <Card>
              <CardHeader>
                <CardTitle>Recent incidents</CardTitle>
                <CardDescription>Sanitized incident summaries from the last 30 days.</CardDescription>
              </CardHeader>
              <CardContent>
                {query.data.incidents.length === 0 ? (
                  <p className="text-sm text-muted-foreground">No incidents in the last 30 days.</p>
                ) : (
                  <ul className="divide-y">
                    {query.data.incidents.map((inc, idx) => (
                      <li key={`${inc.monitor_label}-${inc.opened_at}-${idx}`} className="flex flex-col gap-1 py-3 sm:flex-row sm:items-center sm:justify-between">
                        <div>
                          <p className="text-sm font-medium">{inc.monitor_label}</p>
                          <p className="text-xs text-muted-foreground">
                            {formatDateTime(inc.opened_at)} · {errorCategoryLabel(inc.cause_category)} · {formatDuration(inc.duration_seconds)}
                          </p>
                        </div>
                        <Badge tone={inc.resolved_at ? "success" : "danger"}>{inc.summary}</Badge>
                      </li>
                    ))}
                  </ul>
                )}
              </CardContent>
            </Card>
          </>
        ) : null}
      </main>
    </div>
  );
}
