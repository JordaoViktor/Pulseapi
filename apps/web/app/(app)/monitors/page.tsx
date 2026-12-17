"use client";

import * as React from "react";
import Link from "next/link";
import { useQueryClient } from "@tanstack/react-query";
import { Pause, Pencil, Play, Plus, RefreshCw, Search, Trash2 } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import type { Monitor } from "@/lib/types";
import { formatDateTime, formatRelative } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Select } from "@/components/ui/input";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { StateBadge } from "@/components/state-badge";
import { EmptyState, ErrorState, LoadingState } from "@/components/states";
import { MonitorFormDialog } from "@/features/monitors/monitor-form";
import { useChannels, useMonitors } from "@/hooks/use-api";

export default function MonitorsPage() {
  const qc = useQueryClient();
  const [search, setSearch] = React.useState("");
  const [stateFilter, setStateFilter] = React.useState("");
  const [formOpen, setFormOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<Monitor | null>(null);
  const [deleting, setDeleting] = React.useState<Monitor | null>(null);
  const [busyId, setBusyId] = React.useState<string | null>(null);
  const [notice, setNotice] = React.useState<{ tone: "success" | "danger"; text: string } | null>(null);

  const monitors = useMonitors({ search, state: stateFilter });
  const channels = useChannels();

  const refresh = async () => {
    await Promise.all([
      qc.invalidateQueries({ queryKey: ["monitors"] }),
      qc.invalidateQueries({ queryKey: ["overview"] }),
    ]);
  };

  const runAction = async (fn: () => Promise<unknown>, id: string, success?: string) => {
    setBusyId(id);
    setNotice(null);
    try {
      await fn();
      await refresh();
      if (success) setNotice({ tone: "success", text: success });
    } catch (err) {
      const text = err instanceof ApiError ? err.message : "Action failed.";
      setNotice({ tone: "danger", text });
    } finally {
      setBusyId(null);
    }
  };

  const confirmDelete = async () => {
    if (!deleting) return;
    await runAction(() => api.deleteMonitor(deleting.id), deleting.id, `Deleted ${deleting.name}.`);
    setDeleting(null);
  };

  return (
    <div className="space-y-5">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Monitors</h1>
          <p className="text-sm text-muted-foreground">Create, pause, resume and inspect HTTP(S) availability monitors.</p>
        </div>
        <Button
          onClick={() => {
            setEditing(null);
            setFormOpen(true);
          }}
        >
          <Plus className="h-4 w-4" aria-hidden="true" />
          New monitor
        </Button>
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
        <CardHeader className="gap-4">
          <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <div>
              <CardTitle>Monitored endpoints</CardTitle>
              <CardDescription>Search by name or URL and filter by current state.</CardDescription>
            </div>
            <div className="flex flex-col gap-2 sm:flex-row">
              <div className="relative">
                <Search className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" aria-hidden="true" />
                <Input
                  aria-label="Search monitors"
                  placeholder="Search monitors"
                  className="pl-8 sm:w-56"
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                />
              </div>
              <Select aria-label="Filter by state" value={stateFilter} onChange={(e) => setStateFilter(e.target.value)} className="sm:w-40">
                <option value="">All states</option>
                <option value="operational">Operational</option>
                <option value="degraded">Degraded</option>
                <option value="down">Down</option>
                <option value="paused">Paused</option>
                <option value="pending">Pending</option>
              </Select>
            </div>
          </div>
        </CardHeader>
        <CardContent>
          {monitors.isLoading ? (
            <LoadingState label="Loading monitors…" />
          ) : monitors.isError ? (
            <ErrorState error={monitors.error} onRetry={() => void monitors.refetch()} />
          ) : monitors.data && monitors.data.items.length === 0 ? (
            <EmptyState
              title={search || stateFilter ? "No monitors match your filters" : "No monitors yet"}
              description={
                search || stateFilter
                  ? "Try clearing the search or state filter."
                  : "Create your first monitor to start collecting availability and latency data."
              }
            />
          ) : monitors.data ? (
            <div className="overflow-x-auto">
              <table className="w-full text-left text-sm">
                <thead className="border-b text-xs uppercase text-muted-foreground">
                  <tr>
                    <th className="py-2 pr-3">Monitor</th>
                    <th className="py-2 pr-3">State</th>
                    <th className="py-2 pr-3">Interval</th>
                    <th className="py-2 pr-3">Last check</th>
                    <th className="py-2 text-right">Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {monitors.data.items.map((m) => (
                    <tr key={m.id} className="border-b last:border-0">
                      <td className="max-w-[260px] py-3 pr-3">
                        <Link href={`/monitors/${m.id}`} className="font-medium hover:underline">
                          {m.name}
                        </Link>
                        <p className="truncate font-mono text-xs text-muted-foreground" title={m.url}>
                          {m.method} {m.url}
                        </p>
                      </td>
                      <td className="py-3 pr-3">
                        <StateBadge state={m.state} />
                      </td>
                      <td className="whitespace-nowrap py-3 pr-3 text-xs text-muted-foreground">
                        {m.interval_seconds}s · timeout {m.timeout_ms}ms
                      </td>
                      <td className="whitespace-nowrap py-3 pr-3 text-xs text-muted-foreground" title={formatDateTime(m.last_checked_at)}>
                        {formatRelative(m.last_checked_at)}
                      </td>
                      <td className="py-3">
                        <div className="flex flex-wrap items-center justify-end gap-1">
                          {m.enabled ? (
                            <Button
                              variant="ghost"
                              size="icon"
                              aria-label={`Pause ${m.name}`}
                              title="Pause"
                              disabled={busyId === m.id}
                              onClick={() => void runAction(() => api.pauseMonitor(m.id), m.id, `Paused ${m.name}.`)}
                            >
                              <Pause className="h-4 w-4" />
                            </Button>
                          ) : (
                            <Button
                              variant="ghost"
                              size="icon"
                              aria-label={`Resume ${m.name}`}
                              title="Resume"
                              disabled={busyId === m.id}
                              onClick={() => void runAction(() => api.resumeMonitor(m.id), m.id, `Resumed ${m.name}.`)}
                            >
                              <Play className="h-4 w-4" />
                            </Button>
                          )}
                          <Button
                            variant="ghost"
                            size="icon"
                            aria-label={`Run manual check for ${m.name}`}
                            title="Manual check (10s cooldown)"
                            disabled={busyId === m.id || !m.enabled}
                            onClick={() => void runAction(() => api.manualCheck(m.id), m.id, `Queued a manual check for ${m.name}.`)}
                          >
                            <RefreshCw className="h-4 w-4" />
                          </Button>
                          <Button
                            variant="ghost"
                            size="icon"
                            aria-label={`Edit ${m.name}`}
                            title="Edit"
                            onClick={() => {
                              setEditing(m);
                              setFormOpen(true);
                            }}
                          >
                            <Pencil className="h-4 w-4" />
                          </Button>
                          <Button
                            variant="ghost"
                            size="icon"
                            aria-label={`Delete ${m.name}`}
                            title="Delete"
                            onClick={() => setDeleting(m)}
                          >
                            <Trash2 className="h-4 w-4" />
                          </Button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : null}
        </CardContent>
      </Card>

      <MonitorFormDialog open={formOpen} onOpenChange={setFormOpen} monitor={editing} channels={channels.data?.items ?? []} />

      <Dialog open={Boolean(deleting)} onOpenChange={(open) => !open && setDeleting(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Delete monitor</DialogTitle>
            <DialogDescription>
              Delete <span className="font-medium text-foreground">{deleting?.name}</span>? This permanently removes its check history, jobs, incidents and alert bindings. This cannot be undone.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setDeleting(null)}>
              Cancel
            </Button>
            <Button variant="destructive" onClick={() => void confirmDelete()}>
              Delete monitor
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
