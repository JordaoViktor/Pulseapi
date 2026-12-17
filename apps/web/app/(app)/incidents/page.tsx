"use client";

import * as React from "react";
import Link from "next/link";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Select } from "@/components/ui/input";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { EmptyState, ErrorState, LoadingState } from "@/components/states";
import { IncidentDetailDialog } from "@/features/incidents/incident-detail-dialog";
import { useIncidents } from "@/hooks/use-api";
import { errorCategoryLabel, formatDateTime, formatDuration } from "@/lib/utils";

export default function IncidentsPage() {
  const [state, setState] = React.useState("all");
  const [incidentId, setIncidentId] = React.useState<string | null>(null);
  const query = useIncidents({ state });

  return (
    <div className="space-y-5">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Incidents</h1>
          <p className="text-sm text-muted-foreground">Outage history, cause categories and notification delivery state.</p>
        </div>
        <Select aria-label="Filter incidents by state" value={state} onChange={(e) => setState(e.target.value)} className="sm:w-44">
          <option value="all">All incidents</option>
          <option value="open">Open</option>
          <option value="resolved">Resolved</option>
        </Select>
      </div>

      <Card>
        <CardHeader>
          <CardTitle>Incident history</CardTitle>
          <CardDescription>Incidents open after the failure threshold and resolve after the recovery threshold or operator action.</CardDescription>
        </CardHeader>
        <CardContent>
          {query.isLoading ? (
            <LoadingState label="Loading incidents…" />
          ) : query.isError ? (
            <ErrorState error={query.error} onRetry={() => void query.refetch()} />
          ) : query.data && query.data.items.length === 0 ? (
            <EmptyState
              title={state === "all" ? "No incidents yet" : `No ${state} incidents`}
              description="When consecutive failures reach a monitor's threshold, the incident will appear here."
            />
          ) : query.data ? (
            <div className="overflow-x-auto">
              <table className="w-full text-left text-sm">
                <thead className="border-b text-xs uppercase text-muted-foreground">
                  <tr>
                    <th className="py-2 pr-3">Monitor</th>
                    <th className="py-2 pr-3">State</th>
                    <th className="py-2 pr-3">Opened</th>
                    <th className="py-2 pr-3">Duration</th>
                    <th className="py-2 pr-3">Cause</th>
                    <th className="py-2 pr-3">Resolution</th>
                    <th className="py-2 text-right">Details</th>
                  </tr>
                </thead>
                <tbody>
                  {query.data.items.map((inc) => (
                    <tr key={inc.id} className="border-b last:border-0">
                      <td className="py-3 pr-3">
                        <Link href={`/monitors/${inc.monitor_id}`} className="font-medium hover:underline">
                          {inc.monitor_name}
                        </Link>
                      </td>
                      <td className="py-3 pr-3">
                        <Badge tone={inc.resolved_at ? "success" : "danger"}>{inc.resolved_at ? "Resolved" : "Open"}</Badge>
                      </td>
                      <td className="whitespace-nowrap py-3 pr-3 text-xs" title={formatDateTime(inc.opened_at)}>
                        {formatDateTime(inc.opened_at)}
                      </td>
                      <td className="whitespace-nowrap py-3 pr-3 text-xs">{formatDuration(inc.duration_seconds)}</td>
                      <td className="py-3 pr-3 text-xs">{errorCategoryLabel(inc.opening_reason)}</td>
                      <td className="py-3 pr-3 text-xs">{inc.resolution_reason ? errorCategoryLabel(inc.resolution_reason) : "—"}</td>
                      <td className="py-3 text-right">
                        <Button variant="outline" size="sm" onClick={() => setIncidentId(inc.id)}>
                          Inspect
                        </Button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : null}
        </CardContent>
      </Card>

      <IncidentDetailDialog incidentId={incidentId} open={Boolean(incidentId)} onOpenChange={(open) => !open && setIncidentId(null)} />
    </div>
  );
}
