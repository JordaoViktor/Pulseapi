"use client";

import * as React from "react";
import { useQueryClient } from "@tanstack/react-query";
import { BellRing, Pencil, Plus, Send, Trash2 } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import type { Channel } from "@/lib/types";
import { formatDateTime } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { EmptyState, ErrorState, LoadingState } from "@/components/states";
import { DeliveryBadge } from "@/components/state-badge";
import { ChannelFormDialog } from "@/features/alerts/channel-form";
import { useChannels, useDeliveries } from "@/hooks/use-api";

export default function AlertsPage() {
  const qc = useQueryClient();
  const channels = useChannels();
  const deliveries = useDeliveries();
  const [formOpen, setFormOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<Channel | null>(null);
  const [deleting, setDeleting] = React.useState<Channel | null>(null);
  const [busyId, setBusyId] = React.useState<string | null>(null);
  const [notice, setNotice] = React.useState<{ tone: "success" | "danger"; text: string } | null>(null);

  const testChannel = async (ch: Channel) => {
    setBusyId(ch.id);
    setNotice(null);
    try {
      await api.testChannel(ch.id);
      await qc.invalidateQueries({ queryKey: ["deliveries"] });
      setNotice({ tone: "success", text: `Queued a test notification for ${ch.name}. Delivery attempts appear below.` });
    } catch (err) {
      setNotice({ tone: "danger", text: err instanceof ApiError ? err.message : "Unable to queue test notification." });
    } finally {
      setBusyId(null);
    }
  };

  const confirmDelete = async () => {
    if (!deleting) return;
    setBusyId(deleting.id);
    try {
      await api.deleteChannel(deleting.id);
      await Promise.all([
        qc.invalidateQueries({ queryKey: ["channels"] }),
        qc.invalidateQueries({ queryKey: ["deliveries"] }),
        qc.invalidateQueries({ queryKey: ["monitors"] }),
      ]);
      setNotice({ tone: "success", text: `Deleted channel ${deleting.name}.` });
    } catch (err) {
      setNotice({ tone: "danger", text: err instanceof ApiError ? err.message : "Delete failed." });
    } finally {
      setBusyId(null);
      setDeleting(null);
    }
  };

  return (
    <div className="space-y-5">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Alerts</h1>
          <p className="text-sm text-muted-foreground">Notification channels, test alerts and delivery history. Alerts are deduplicated per incident transition.</p>
        </div>
        <Button
          onClick={() => {
            setEditing(null);
            setFormOpen(true);
          }}
        >
          <Plus className="h-4 w-4" aria-hidden="true" /> New channel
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
        <CardHeader>
          <CardTitle>Notification channels</CardTitle>
          <CardDescription>
            SMTP uses the operator-configured mail server; Slack and Discord require provider allowlisted HTTPS webhooks. Secrets are encrypted and redacted in responses and logs.
          </CardDescription>
        </CardHeader>
        <CardContent>
          {channels.isLoading ? (
            <LoadingState label="Loading channels…" />
          ) : channels.isError ? (
            <ErrorState error={channels.error} onRetry={() => void channels.refetch()} />
          ) : channels.data && channels.data.items.length === 0 ? (
            <EmptyState title="No notification channels" description="Add SMTP, Slack or Discord to receive deduplicated incident and TLS alerts." />
          ) : channels.data ? (
            <ul className="divide-y">
              {channels.data.items.map((ch) => (
                <li key={ch.id} className="flex flex-col gap-3 py-3 sm:flex-row sm:items-center sm:justify-between">
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <BellRing className="h-4 w-4 text-muted-foreground" aria-hidden="true" />
                      <span className="font-medium">{ch.name}</span>
                      <Badge tone="neutral">{ch.type.toUpperCase()}</Badge>
                      <Badge tone={ch.enabled ? "success" : "muted"}>{ch.enabled ? "Enabled" : "Disabled"}</Badge>
                    </div>
                    <p className="mt-1 truncate text-xs text-muted-foreground">{ch.summary}</p>
                  </div>
                  <div className="flex items-center gap-1">
                    <Button variant="outline" size="sm" disabled={busyId === ch.id} onClick={() => void testChannel(ch)}>
                      <Send className="h-3.5 w-3.5" aria-hidden="true" /> Send test
                    </Button>
                    <Button
                      variant="ghost"
                      size="icon"
                      aria-label={`Edit ${ch.name}`}
                      title="Edit"
                      onClick={() => {
                        setEditing(ch);
                        setFormOpen(true);
                      }}
                    >
                      <Pencil className="h-4 w-4" />
                    </Button>
                    <Button variant="ghost" size="icon" aria-label={`Delete ${ch.name}`} title="Delete" onClick={() => setDeleting(ch)}>
                      <Trash2 className="h-4 w-4" />
                    </Button>
                  </div>
                </li>
              ))}
            </ul>
          ) : null}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>Recent deliveries</CardTitle>
          <CardDescription>Retries are bounded (5 attempts). Most permanent 4xx or configuration errors are terminal; transient errors and 429/5xx retry with backoff.</CardDescription>
        </CardHeader>
        <CardContent>
          {deliveries.isLoading ? (
            <LoadingState />
          ) : deliveries.isError ? (
            <ErrorState error={deliveries.error} onRetry={() => void deliveries.refetch()} />
          ) : deliveries.data && deliveries.data.items.length === 0 ? (
            <EmptyState title="No deliveries yet" description="Incident alerts, TLS expiry reminders and test notifications appear here." />
          ) : deliveries.data ? (
            <div className="overflow-x-auto">
              <table className="w-full text-left text-sm">
                <thead className="border-b text-xs uppercase text-muted-foreground">
                  <tr>
                    <th className="py-2 pr-3">Created</th>
                    <th className="py-2 pr-3">Channel</th>
                    <th className="py-2 pr-3">Event</th>
                    <th className="py-2 pr-3">Status</th>
                    <th className="py-2 pr-3">Attempts</th>
                    <th className="py-2">Last error</th>
                  </tr>
                </thead>
                <tbody>
                  {deliveries.data.items.map((d) => (
                    <tr key={d.id} className="border-b last:border-0">
                      <td className="whitespace-nowrap py-2 pr-3 text-xs" title={formatDateTime(d.created_at)}>
                        {formatDateTime(d.created_at)}
                      </td>
                      <td className="py-2 pr-3">
                        <span className="font-medium">{d.channel_name}</span>
                        <span className="ml-1 text-xs text-muted-foreground">({d.channel_type})</span>
                      </td>
                      <td className="py-2 pr-3 font-mono text-xs">{d.event_type}</td>
                      <td className="py-2 pr-3">
                        <DeliveryBadge status={d.status} />
                      </td>
                      <td className="py-2 pr-3">{d.attempts}</td>
                      <td className="max-w-[260px] truncate py-2 text-xs text-muted-foreground" title={d.last_error ?? ""}>
                        {d.last_error ?? "—"}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : null}
        </CardContent>
      </Card>

      <ChannelFormDialog open={formOpen} onOpenChange={setFormOpen} channel={editing} />

      <Dialog open={Boolean(deleting)} onOpenChange={(open) => !open && setDeleting(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Delete channel</DialogTitle>
            <DialogDescription>
              Delete <span className="font-medium text-foreground">{deleting?.name}</span>? Monitor bindings and delivery history for this channel will be removed.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setDeleting(null)}>
              Cancel
            </Button>
            <Button variant="destructive" onClick={() => void confirmDelete()}>
              Delete channel
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
