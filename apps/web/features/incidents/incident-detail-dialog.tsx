"use client";

import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { DeliveryBadge } from "@/components/state-badge";
import { ErrorState, LoadingState } from "@/components/states";
import { useIncident } from "@/hooks/use-api";
import {
  deliveryStatusLabel,
  errorCategoryLabel,
  formatDateTime,
  formatDuration,
} from "@/lib/utils";

export function IncidentDetailDialog({
  incidentId,
  open,
  onOpenChange,
}: {
  incidentId: string | null;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const query = useIncident(open ? incidentId : null);
  const incident = query.data?.incident;
  const deliveries = query.data?.deliveries ?? [];

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>Incident details</DialogTitle>
          <DialogDescription>Incident timeline and notification delivery attempts.</DialogDescription>
        </DialogHeader>
        {query.isLoading ? (
          <LoadingState label="Loading incident…" />
        ) : query.isError ? (
          <ErrorState error={query.error} onRetry={() => void query.refetch()} />
        ) : incident ? (
          <div className="space-y-4">
            <dl className="grid gap-3 sm:grid-cols-2">
              <div>
                <dt className="text-xs text-muted-foreground">Monitor</dt>
                <dd className="text-sm font-medium">{incident.monitor_name}</dd>
              </div>
              <div>
                <dt className="text-xs text-muted-foreground">Status</dt>
                <dd className="text-sm font-medium">{incident.resolved_at ? "Resolved" : "Open"}</dd>
              </div>
              <div>
                <dt className="text-xs text-muted-foreground">Opened</dt>
                <dd className="text-sm">{formatDateTime(incident.opened_at)}</dd>
              </div>
              <div>
                <dt className="text-xs text-muted-foreground">Resolved</dt>
                <dd className="text-sm">{incident.resolved_at ? formatDateTime(incident.resolved_at) : "Ongoing"}</dd>
              </div>
              <div>
                <dt className="text-xs text-muted-foreground">Duration</dt>
                <dd className="text-sm">{formatDuration(incident.duration_seconds)}</dd>
              </div>
              <div>
                <dt className="text-xs text-muted-foreground">Cause category</dt>
                <dd className="text-sm">{errorCategoryLabel(incident.opening_reason)}</dd>
              </div>
              <div>
                <dt className="text-xs text-muted-foreground">Resolution</dt>
                <dd className="text-sm">
                  {incident.resolution_reason ? errorCategoryLabel(incident.resolution_reason) : "—"}
                </dd>
              </div>
              <div>
                <dt className="text-xs text-muted-foreground">Last failure</dt>
                <dd className="text-sm">{formatDateTime(incident.last_failure_at)}</dd>
              </div>
            </dl>
            <div>
              <h4 className="mb-2 text-sm font-semibold">Notification deliveries</h4>
              {deliveries.length === 0 ? (
                <p className="rounded-md border border-dashed p-3 text-sm text-muted-foreground">
                  No notification deliveries for this incident. Bind a channel to the monitor or check channel settings.
                </p>
              ) : (
                <div className="overflow-x-auto rounded-md border">
                  <table className="w-full text-left text-sm">
                    <thead className="border-b bg-muted/50 text-xs uppercase text-muted-foreground">
                      <tr>
                        <th className="px-3 py-2">Channel</th>
                        <th className="px-3 py-2">Event</th>
                        <th className="px-3 py-2">Status</th>
                        <th className="px-3 py-2">Attempts</th>
                        <th className="px-3 py-2">Last error</th>
                      </tr>
                    </thead>
                    <tbody>
                      {deliveries.map((d) => (
                        <tr key={d.id} className="border-b last:border-0">
                          <td className="px-3 py-2">
                            <span className="font-medium">{d.channel_name}</span>
                            <span className="ml-1 text-xs text-muted-foreground">({d.channel_type})</span>
                          </td>
                          <td className="px-3 py-2 font-mono text-xs">{d.event_type}</td>
                          <td className="px-3 py-2">
                            <DeliveryBadge status={d.status} />
                            <span className="sr-only">{deliveryStatusLabel(d.status)}</span>
                          </td>
                          <td className="px-3 py-2">{d.attempts}</td>
                          <td className="max-w-[220px] truncate px-3 py-2 text-xs text-muted-foreground" title={d.last_error ?? ""}>
                            {d.last_error ?? "—"}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </div>
          </div>
        ) : null}
      </DialogContent>
    </Dialog>
  );
}
