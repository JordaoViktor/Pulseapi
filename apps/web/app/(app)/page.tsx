"use client";

import * as React from "react";
import Link from "next/link";
import { Activity, AlertTriangle, Clock, Gauge, ShieldAlert } from "lucide-react";
import { WindowSelector } from "@/components/window-selector";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { StateBadge } from "@/components/state-badge";
import { EmptyState, ErrorState, LoadingState } from "@/components/states";
import { UptimeTimeline } from "@/features/charts/uptime-timeline";
import { useOverview } from "@/hooks/use-api";
import type { WindowKey } from "@/lib/types";
import {
  errorCategoryLabel,
  formatDateTime,
  formatDuration,
  formatMs,
  formatPercent,
  formatRelative,
  summarizeErrors,
} from "@/lib/utils";

export default function OverviewPage() {
  const [windowKey, setWindowKey] = React.useState<WindowKey>("24h");
  const query = useOverview(windowKey);
  const data = query.data;

  return (
    <div className="space-y-6">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Overview</h1>
          <p className="text-sm text-muted-foreground">
            Availability, latency and coverage for the selected window. Demo values, when seeded, are synthetic fixtures.
          </p>
        </div>
        <WindowSelector value={windowKey} onChange={setWindowKey} />
      </div>

      {query.isLoading ? (
        <LoadingState label="Loading overview…" />
      ) : query.isError ? (
        <ErrorState error={query.error} onRetry={() => void query.refetch()} />
      ) : data ? (
        <>
          <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-5">
            <Card>
              <CardHeader className="pb-2">
                <CardDescription className="flex items-center gap-1.5">
                  <Activity className="h-3.5 w-3.5" aria-hidden="true" /> Monitors
                </CardDescription>
                <CardTitle className="text-2xl">{data.counts.total}</CardTitle>
              </CardHeader>
              <CardContent className="text-xs text-muted-foreground">
                {data.enabled_monitors} enabled · {data.counts.by_state.down ?? 0} down · {data.counts.by_state.degraded ?? 0} degraded ·{" "}
                {data.counts.by_state.paused ?? 0} paused
              </CardContent>
            </Card>
            <Card>
              <CardHeader className="pb-2">
                <CardDescription className="flex items-center gap-1.5">
                  <ShieldAlert className="h-3.5 w-3.5" aria-hidden="true" /> Availability
                </CardDescription>
                <CardTitle className="text-2xl">{data.no_data ? "No data" : formatPercent(data.availability)}</CardTitle>
              </CardHeader>
              <CardContent className="text-xs text-muted-foreground">
                {data.no_data
                  ? "No completed scheduled probes in this window."
                  : `${data.successful} succeeded / ${data.completed} completed scheduled probes (manual excluded).`}
              </CardContent>
            </Card>
            <Card>
              <CardHeader className="pb-2">
                <CardDescription className="flex items-center gap-1.5">
                  <Gauge className="h-3.5 w-3.5" aria-hidden="true" /> Latency p50 / p95
                </CardDescription>
                <CardTitle className="text-2xl">
                  {formatMs(data.latency_p50_ms)} <span className="text-base text-muted-foreground">/ {formatMs(data.latency_p95_ms)}</span>
                </CardTitle>
              </CardHeader>
              <CardContent className="text-xs text-muted-foreground">
                Mean {formatMs(data.latency_mean_ms)} over successful probes in the {data.window} window.
              </CardContent>
            </Card>
            <Card>
              <CardHeader className="pb-2">
                <CardDescription className="flex items-center gap-1.5">
                  <Clock className="h-3.5 w-3.5" aria-hidden="true" /> Data coverage
                </CardDescription>
                <CardTitle className="text-2xl">{formatPercent(data.coverage, 0)}</CardTitle>
              </CardHeader>
              <CardContent className="text-xs text-muted-foreground">
                Expected {data.expected_checks} · completed {data.completed} · missed {data.missed_checks}. Paused periods and missed slots are never counted as successful.
              </CardContent>
            </Card>
            <Card>
              <CardHeader className="pb-2">
                <CardDescription className="flex items-center gap-1.5">
                  <AlertTriangle className="h-3.5 w-3.5" aria-hidden="true" /> Active incidents
                </CardDescription>
                <CardTitle className="text-2xl">{data.active_incidents}</CardTitle>
              </CardHeader>
              <CardContent className="text-xs text-muted-foreground">
                {data.failed > 0 ? summarizeErrors(data.error_categories) : "No failed scheduled probes in this window."}
              </CardContent>
            </Card>
          </div>

          <Card>
            <CardHeader>
              <CardTitle>Status history</CardTitle>
              <CardDescription>
                Window: {data.window} · {formatDateTime(data.from)} to {formatDateTime(data.to)} (rendered in your local timezone).
              </CardDescription>
            </CardHeader>
            <CardContent>
              <UptimeTimeline buckets={data.buckets} />
            </CardContent>
          </Card>

          <div className="grid gap-4 lg:grid-cols-2">
            <Card>
              <CardHeader className="flex flex-row items-center justify-between space-y-0">
                <div>
                  <CardTitle>Open incidents</CardTitle>
                  <CardDescription>Latest active incidents across monitors.</CardDescription>
                </div>
                <Link href="/incidents" className="text-sm font-medium text-primary hover:underline">
                  View all
                </Link>
              </CardHeader>
              <CardContent>
                {data.recent_incidents.length === 0 ? (
                  <EmptyState title="No open incidents" description="Anything crossing its failure threshold will appear here." />
                ) : (
                  <ul className="divide-y">
                    {data.recent_incidents.map((inc) => (
                      <li key={inc.id} className="flex items-center justify-between gap-3 py-2.5">
                        <div className="min-w-0">
                          <Link href={`/monitors/${inc.monitor_id}`} className="truncate text-sm font-medium hover:underline">
                            {inc.monitor_name}
                          </Link>
                          <p className="text-xs text-muted-foreground">
                            {errorCategoryLabel(inc.opening_reason)} · opened {formatRelative(inc.opened_at)}
                          </p>
                        </div>
                        <span className="whitespace-nowrap text-xs text-muted-foreground">{formatDuration(inc.duration_seconds)}</span>
                      </li>
                    ))}
                  </ul>
                )}
              </CardContent>
            </Card>

            <Card>
              <CardHeader>
                <CardTitle>Recent events</CardTitle>
                <CardDescription>Most recent persisted probe results (scheduled and manual).</CardDescription>
              </CardHeader>
              <CardContent>
                {data.recent_events.length === 0 ? (
                  <EmptyState title="No check results yet" description="Create a monitor and wait for the worker to complete a check." />
                ) : (
                  <div className="overflow-x-auto">
                    <table className="w-full text-left text-sm">
                      <thead className="text-xs uppercase text-muted-foreground">
                        <tr className="border-b">
                          <th className="py-2 pr-3">Time</th>
                          <th className="py-2 pr-3">Monitor</th>
                          <th className="py-2 pr-3">Result</th>
                          <th className="py-2">Latency</th>
                        </tr>
                      </thead>
                      <tbody>
                        {data.recent_events.map((ev, idx) => (
                          <tr key={`${ev.monitor_id}-${ev.scheduled_at}-${idx}`} className="border-b last:border-0">
                            <td className="whitespace-nowrap py-2 pr-3 text-xs text-muted-foreground" title={formatDateTime(ev.scheduled_at)}>
                              {formatRelative(ev.finished_at)}
                            </td>
                            <td className="max-w-[140px] truncate py-2 pr-3">
                              <Link href={`/monitors/${ev.monitor_id}`} className="hover:underline">
                                {ev.monitor_name}
                              </Link>
                            </td>
                            <td className="py-2 pr-3">
                              <span className={ev.success ? "text-success" : "text-destructive"}>
                                {ev.success ? "Success" : errorCategoryLabel(ev.error_code)}
                              </span>
                              {ev.http_status ? <span className="ml-1 text-xs text-muted-foreground">HTTP {ev.http_status}</span> : null}
                            </td>
                            <td className="whitespace-nowrap py-2 text-xs">{formatMs(ev.latency_ms)}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </CardContent>
            </Card>
          </div>
        </>
      ) : null}
    </div>
  );
}
