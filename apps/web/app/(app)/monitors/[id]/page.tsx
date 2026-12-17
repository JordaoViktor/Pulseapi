"use client";

import * as React from "react";
import Link from "next/link";
import { useParams, useRouter } from "next/navigation";
import { useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, Pause, Pencil, Play, RefreshCw, Trash2 } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import type { CheckResult, WindowKey } from "@/lib/types";
import {
  errorCategoryLabel,
  formatDateTime,
  formatDuration,
  formatMs,
  formatPercent,
  formatRelative,
  summarizeErrors,
} from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { StateBadge } from "@/components/state-badge";
import { EmptyState, ErrorState, LoadingState } from "@/components/states";
import { WindowSelector } from "@/components/window-selector";
import { LatencyChart } from "@/features/charts/latency-chart";
import { UptimeTimeline } from "@/features/charts/uptime-timeline";
import { IncidentDetailDialog } from "@/features/incidents/incident-detail-dialog";
import { MonitorFormDialog } from "@/features/monitors/monitor-form";
import { useChannels, useChecks, useIncidents, useMonitor, useMonitorMetrics } from "@/hooks/use-api";

export default function MonitorDetailPage() {
  const params = useParams<{ id: string }>();
  const id = params.id;
  const router = useRouter();
  const qc = useQueryClient();
  const [windowKey, setWindowKey] = React.useState<WindowKey>("1h");
  const [editOpen, setEditOpen] = React.useState(false);
  const [deleteOpen, setDeleteOpen] = React.useState(false);
  const [incidentId, setIncidentId] = React.useState<string | null>(null);
  const [busy, setBusy] = React.useState(false);
  const [notice, setNotice] = React.useState<{ tone: "success" | "danger"; text: string } | null>(null);

  const monitor = useMonitor(id);
  const metrics = useMonitorMetrics(id, windowKey);
  const checks = useChecks(id);
  const incidents = useIncidents({ monitorId: id });
  const channels = useChannels();

  const refresh = async () => {
    await Promise.all([
      qc.invalidateQueries({ queryKey: ["monitor", id] }),
      qc.invalidateQueries({ queryKey: ["metrics", id] }),
      qc.invalidateQueries({ queryKey: ["monitors"] }),
      qc.invalidateQueries({ queryKey: ["overview"] }),
    ]);
  };

  const runAction = async (fn: () => Promise<unknown>, success: string) => {
    setBusy(true);
    setNotice(null);
    try {
      await fn();
      await refresh();
      setNotice({ tone: "success", text: success });
    } catch (err) {
      setNotice({ tone: "danger", text: err instanceof ApiError ? err.message : "Action failed." });
    } finally {
      setBusy(false);
    }
  };

  const onDelete = async () => {
    setBusy(true);
    try {
      await api.deleteMonitor(id);
      await qc.invalidateQueries({ queryKey: ["monitors"] });
      await qc.invalidateQueries({ queryKey: ["overview"] });
      router.push("/monitors");
    } catch (err) {
      setNotice({ tone: "danger", text: err instanceof ApiError ? err.message : "Delete failed." });
      setDeleteOpen(false);
    } finally {
      setBusy(false);
    }
  };

  if (monitor.isLoading) {
    return <LoadingState label="Loading monitor…" />;
  }
  if (monitor.isError || !monitor.data) {
    return (
      <div className="space-y-3">
        <Link href="/monitors" className="inline-flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground">
          <ArrowLeft className="h-4 w-4" aria-hidden="true" /> Back to monitors
        </Link>
        <ErrorState error={monitor.error} onRetry={() => void monitor.refetch()} />
      </div>
    );
  }
  const m = monitor.data;
  const metricData = metrics.data;
  const allChecks: CheckResult[] = checks.data?.pages.flatMap((p) => p.items ?? []) ?? [];

  return (
    <div className="space-y-5">
      <div>
        <Link href="/monitors" className="inline-flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground">
          <ArrowLeft className="h-4 w-4" aria-hidden="true" /> Back to monitors
        </Link>
      </div>

      <div className="flex flex-col gap-3 lg:flex-row lg:items-start lg:justify-between">
        <div className="min-w-0 space-y-1.5">
          <div className="flex flex-wrap items-center gap-2">
            <h1 className="text-2xl font-semibold tracking-tight">{m.name}</h1>
            <StateBadge state={m.state} />
          </div>
          <p className="break-all font-mono text-xs text-muted-foreground">
            {m.method} {m.url}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {m.enabled ? (
            <Button variant="outline" size="sm" disabled={busy} onClick={() => void runAction(() => api.pauseMonitor(m.id), `Paused ${m.name}.`)}>
              <Pause className="h-4 w-4" aria-hidden="true" /> Pause
            </Button>
          ) : (
            <Button variant="outline" size="sm" disabled={busy} onClick={() => void runAction(() => api.resumeMonitor(m.id), `Resumed ${m.name}.`)}>
              <Play className="h-4 w-4" aria-hidden="true" /> Resume
            </Button>
          )}
          <Button
            variant="outline"
            size="sm"
            disabled={busy || !m.enabled}
            onClick={() => void runAction(() => api.manualCheck(m.id), "Manual check queued (10s cooldown; excluded from scheduled uptime).")}
          >
            <RefreshCw className="h-4 w-4" aria-hidden="true" /> Manual check
          </Button>
          <Button variant="outline" size="sm" onClick={() => setEditOpen(true)}>
            <Pencil className="h-4 w-4" aria-hidden="true" /> Edit
          </Button>
          <Button variant="outline" size="sm" className="text-destructive" onClick={() => setDeleteOpen(true)}>
            <Trash2 className="h-4 w-4" aria-hidden="true" /> Delete
          </Button>
        </div>
      </div>

      {notice ? (
        <p
          className={`rounded-md border p-3 text-sm ${notice.tone === "success" ? "border-success/40 bg-success/10 text-success" : "border-destructive/40 bg-destructive/5 text-destructive"}`}
          role="status"
        >
          {notice.text}
        </p>
      ) : null}

      <Card>
        <CardHeader>
          <CardTitle>Configuration</CardTitle>
          <CardDescription>Current monitor policy and TLS certificate expiry.</CardDescription>
        </CardHeader>
        <CardContent>
          <dl className="grid gap-4 text-sm sm:grid-cols-2 lg:grid-cols-4">
            <div>
              <dt className="text-xs text-muted-foreground">Interval / timeout</dt>
              <dd>{m.interval_seconds}s / {m.timeout_ms}ms</dd>
            </div>
            <div>
              <dt className="text-xs text-muted-foreground">Expected status</dt>
              <dd>{m.expected_status_min}–{m.expected_status_max}</dd>
            </div>
            <div>
              <dt className="text-xs text-muted-foreground">Failure / recovery thresholds</dt>
              <dd>{m.failure_threshold} failed / {m.recovery_threshold} successful</dd>
            </div>
            <div>
              <dt className="text-xs text-muted-foreground">Follow redirects</dt>
              <dd>{m.follow_redirects ? "Enabled (max 3 validated hops)" : "Disabled"}</dd>
            </div>
            <div>
              <dt className="text-xs text-muted-foreground">TLS warning threshold</dt>
              <dd>{m.tls_warn_days} days</dd>
            </div>
            <div>
              <dt className="text-xs text-muted-foreground">TLS certificate expires</dt>
              <dd>
                {m.tls_not_after ? formatDateTime(m.tls_not_after) : "Not recorded (HTTP or no TLS check yet)"}
              </dd>
            </div>
            <div>
              <dt className="text-xs text-muted-foreground">Last checked</dt>
              <dd title={formatDateTime(m.last_checked_at)}>{formatRelative(m.last_checked_at)}</dd>
            </div>
            <div>
              <dt className="text-xs text-muted-foreground">Alert channels / config version</dt>
              <dd>{(m.channel_ids?.length ?? 0)} bound · v{m.config_version}</dd>
            </div>
          </dl>
        </CardContent>
      </Card>

      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h2 className="text-lg font-semibold">Performance</h2>
          <p className="text-sm text-muted-foreground">Manual checks are excluded from scheduled uptime and latency aggregates.</p>
        </div>
        <WindowSelector value={windowKey} onChange={setWindowKey} />
      </div>

      {metrics.isLoading ? (
        <LoadingState label="Loading metrics…" />
      ) : metrics.isError ? (
        <ErrorState error={metrics.error} onRetry={() => void metrics.refetch()} />
      ) : metricData ? (
        <>
          <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
            <Card>
              <CardHeader className="pb-2">
                <CardDescription>Availability</CardDescription>
                <CardTitle className="text-2xl">{metricData.no_data ? "No data" : formatPercent(metricData.availability)}</CardTitle>
              </CardHeader>
              <CardContent className="text-xs text-muted-foreground">
                {metricData.no_data
                  ? "No completed scheduled probes in this window."
                  : `${metricData.successful} succeeded / ${metricData.completed} completed scheduled probes.`}
              </CardContent>
            </Card>
            <Card>
              <CardHeader className="pb-2">
                <CardDescription>Latency p50 / p95 / mean</CardDescription>
                <CardTitle className="text-2xl">{formatMs(metricData.latency_p50_ms)}</CardTitle>
              </CardHeader>
              <CardContent className="text-xs text-muted-foreground">
                p95 {formatMs(metricData.latency_p95_ms)} · mean {formatMs(metricData.latency_mean_ms)} · successful probes only.
              </CardContent>
            </Card>
            <Card>
              <CardHeader className="pb-2">
                <CardDescription>Coverage ({metricData.window})</CardDescription>
                <CardTitle className="text-2xl">{formatPercent(metricData.coverage, 0)}</CardTitle>
              </CardHeader>
              <CardContent className="text-xs text-muted-foreground">
                Expected {metricData.expected_checks} · completed {metricData.completed} · missed {metricData.missed_checks}.
              </CardContent>
            </Card>
            <Card>
              <CardHeader className="pb-2">
                <CardDescription>Failures</CardDescription>
                <CardTitle className="text-2xl">{metricData.failed}</CardTitle>
              </CardHeader>
              <CardContent className="text-xs text-muted-foreground">{summarizeErrors(metricData.error_categories)}</CardContent>
            </Card>
          </div>

          <Card>
            <CardHeader>
              <CardTitle>Status history</CardTitle>
              <CardDescription>
                {formatDateTime(metricData.from)} to {formatDateTime(metricData.to)} · window {metricData.window}
              </CardDescription>
            </CardHeader>
            <CardContent>
              <UptimeTimeline buckets={metricData.buckets} />
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>Response latency</CardTitle>
              <CardDescription>Average and p95 latency per bucket for successful scheduled probes.</CardDescription>
            </CardHeader>
            <CardContent>
              <LatencyChart buckets={metricData.buckets} windowKey={metricData.window} />
            </CardContent>
          </Card>
        </>
      ) : null}

      <div className="grid gap-4 xl:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle>Incident history</CardTitle>
            <CardDescription>Incidents opened for this monitor.</CardDescription>
          </CardHeader>
          <CardContent>
            {incidents.isLoading ? (
              <LoadingState />
            ) : incidents.isError ? (
              <ErrorState error={incidents.error} />
            ) : incidents.data && incidents.data.items.length > 0 ? (
              <ul className="divide-y">
                {incidents.data.items.map((inc) => (
                  <li key={inc.id} className="flex items-center justify-between gap-3 py-2.5">
                    <div className="min-w-0">
                      <p className="text-sm font-medium">
                        {inc.resolved_at ? "Resolved" : "Open"} · {errorCategoryLabel(inc.opening_reason)}
                      </p>
                      <p className="text-xs text-muted-foreground">
                        {formatDateTime(inc.opened_at)} · {formatDuration(inc.duration_seconds)}
                      </p>
                    </div>
                    <Button variant="outline" size="sm" onClick={() => setIncidentId(inc.id)}>
                      Details
                    </Button>
                  </li>
                ))}
              </ul>
            ) : (
              <EmptyState title="No incidents" description="Failures that reach the threshold will create an incident here." />
            )}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>Recent checks</CardTitle>
            <CardDescription>Scheduled and manual probe results, newest first.</CardDescription>
          </CardHeader>
          <CardContent>
            {checks.isLoading ? (
              <LoadingState />
            ) : checks.isError ? (
              <ErrorState error={checks.error} onRetry={() => void checks.refetch()} />
            ) : allChecks.length === 0 ? (
              <EmptyState title="No check results yet" description="The worker will persist results as scheduled checks complete." />
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full text-left text-sm">
                  <thead className="border-b text-xs uppercase text-muted-foreground">
                    <tr>
                      <th className="py-2 pr-3">Time</th>
                      <th className="py-2 pr-3">Source</th>
                      <th className="py-2 pr-3">Result</th>
                      <th className="py-2 pr-3">HTTP</th>
                      <th className="py-2">Latency</th>
                    </tr>
                  </thead>
                  <tbody>
                    {allChecks.map((c) => (
                      <tr key={c.id} className="border-b last:border-0">
                        <td className="whitespace-nowrap py-2 pr-3 text-xs" title={formatDateTime(c.finished_at)}>
                          {formatRelative(c.finished_at)}
                        </td>
                        <td className="py-2 pr-3">
                          <Badge tone={c.source === "manual" ? "primary" : "neutral"}>{c.source}</Badge>
                        </td>
                        <td className="py-2 pr-3">
                          <span className={c.success ? "text-success" : "text-destructive"}>
                            {c.success ? "Success" : errorCategoryLabel(c.error_code)}
                          </span>
                        </td>
                        <td className="py-2 pr-3 text-xs">{c.http_status ?? "—"}</td>
                        <td className="whitespace-nowrap py-2 text-xs" title={c.dns_ms != null ? `DNS ${c.dns_ms}ms · connect ${c.connect_ms ?? "—"}ms · TLS ${c.tls_ms ?? "—"}ms · TTFB ${c.ttfb_ms ?? "—"}ms` : undefined}>
                          {formatMs(c.latency_ms)}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
                {checks.hasNextPage ? (
                  <Button
                    variant="outline"
                    size="sm"
                    className="mt-3"
                    disabled={checks.isFetchingNextPage}
                    onClick={() => void checks.fetchNextPage()}
                  >
                    {checks.isFetchingNextPage ? "Loading…" : "Load more"}
                  </Button>
                ) : null}
              </div>
            )}
          </CardContent>
        </Card>
      </div>

      <MonitorFormDialog open={editOpen} onOpenChange={setEditOpen} monitor={m} channels={channels.data?.items ?? []} />
      <IncidentDetailDialog incidentId={incidentId} open={Boolean(incidentId)} onOpenChange={(open) => !open && setIncidentId(null)} />
      <Dialog open={deleteOpen} onOpenChange={setDeleteOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Delete monitor</DialogTitle>
            <DialogDescription>
              Delete <span className="font-medium text-foreground">{m.name}</span>? This permanently removes its check history, jobs, incidents and alert bindings.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setDeleteOpen(false)}>
              Cancel
            </Button>
            <Button variant="destructive" disabled={busy} onClick={() => void onDelete()}>
              Delete monitor
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
