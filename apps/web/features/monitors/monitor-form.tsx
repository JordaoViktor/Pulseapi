"use client";

import * as React from "react";
import { AlertTriangle } from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import { api, ApiError } from "@/lib/api";
import type { Channel, Monitor } from "@/lib/types";
import { hasSensitiveQuery } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";

interface FormState {
  name: string;
  url: string;
  method: "GET" | "HEAD";
  interval_seconds: string;
  timeout_ms: string;
  expected_status_min: string;
  expected_status_max: string;
  failure_threshold: string;
  recovery_threshold: string;
  tls_warn_days: string;
  follow_redirects: boolean;
  channel_ids: string[];
}

function defaults(monitor?: Monitor | null): FormState {
  return {
    name: monitor?.name ?? "",
    url: monitor?.url ?? "",
    method: monitor?.method ?? "GET",
    interval_seconds: String(monitor?.interval_seconds ?? 60),
    timeout_ms: String(monitor?.timeout_ms ?? 10000),
    expected_status_min: String(monitor?.expected_status_min ?? 200),
    expected_status_max: String(monitor?.expected_status_max ?? 299),
    failure_threshold: String(monitor?.failure_threshold ?? 3),
    recovery_threshold: String(monitor?.recovery_threshold ?? 2),
    tls_warn_days: String(monitor?.tls_warn_days ?? 14),
    follow_redirects: monitor?.follow_redirects ?? false,
    channel_ids: monitor?.channel_ids ?? [],
  };
}

export function MonitorFormDialog({
  open,
  onOpenChange,
  monitor,
  channels,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  monitor?: Monitor | null;
  channels: Channel[];
}) {
  const qc = useQueryClient();
  const [form, setForm] = React.useState<FormState>(() => defaults(monitor));
  const [fieldErrors, setFieldErrors] = React.useState<Record<string, string>>({});
  const [error, setError] = React.useState<string | null>(null);
  const [submitting, setSubmitting] = React.useState(false);

  React.useEffect(() => {
    if (open) {
      setForm(defaults(monitor));
      setFieldErrors({});
      setError(null);
    }
  }, [open, monitor]);

  const set = <K extends keyof FormState>(key: K, value: FormState[K]) => setForm((prev) => ({ ...prev, [key]: value }));

  const toggleChannel = (id: string) => {
    setForm((prev) => ({
      ...prev,
      channel_ids: prev.channel_ids.includes(id) ? prev.channel_ids.filter((c) => c !== id) : [...prev.channel_ids, id],
    }));
  };

  const submit = async (event: React.FormEvent) => {
    event.preventDefault();
    setSubmitting(true);
    setError(null);
    setFieldErrors({});
    const payload = {
      name: form.name.trim(),
      url: form.url.trim(),
      method: form.method,
      interval_seconds: Number(form.interval_seconds),
      timeout_ms: Number(form.timeout_ms),
      expected_status_min: Number(form.expected_status_min),
      expected_status_max: Number(form.expected_status_max),
      failure_threshold: Number(form.failure_threshold),
      recovery_threshold: Number(form.recovery_threshold),
      tls_warn_days: Number(form.tls_warn_days),
      follow_redirects: form.follow_redirects,
      channel_ids: form.channel_ids,
    };
    try {
      if (monitor) {
        await api.updateMonitor(monitor.id, payload);
      } else {
        await api.createMonitor(payload);
      }
      await Promise.all([
        qc.invalidateQueries({ queryKey: ["monitors"] }),
        qc.invalidateQueries({ queryKey: ["overview"] }),
        monitor ? qc.invalidateQueries({ queryKey: ["monitor", monitor.id] }) : Promise.resolve(),
      ]);
      onOpenChange(false);
    } catch (err) {
      if (err instanceof ApiError) {
        setError(err.message);
        if (err.fields) setFieldErrors(err.fields);
      } else {
        setError("Unable to save monitor.");
      }
    } finally {
      setSubmitting(false);
    }
  };

  const fieldError = (name: string) =>
    fieldErrors[name] ? (
      <p className="text-xs text-destructive" role="alert">
        {fieldErrors[name]}
      </p>
    ) : null;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{monitor ? "Edit monitor" : "Create monitor"}</DialogTitle>
          <DialogDescription>Configure the HTTP(S) endpoint, check cadence, thresholds and alert channels.</DialogDescription>
        </DialogHeader>
        <form onSubmit={submit} className="space-y-4">
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="space-y-1.5 sm:col-span-2">
              <Label htmlFor="monitor-name">Name</Label>
              <Input id="monitor-name" value={form.name} onChange={(e) => set("name", e.target.value)} required maxLength={120} />
              {fieldError("name")}
            </div>
            <div className="space-y-1.5 sm:col-span-2">
              <Label htmlFor="monitor-url">URL</Label>
              <Input
                id="monitor-url"
                value={form.url}
                onChange={(e) => set("url", e.target.value)}
                required
                placeholder="https://api.example.com/health"
                spellCheck={false}
              />
              {fieldError("url")}
              {hasSensitiveQuery(form.url) ? (
                <p className="flex items-start gap-1.5 text-xs text-warning">
                  <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                  The URL query string looks like it contains a secret. Prefer non-sensitive health endpoints; URLs are stored for owner access only.
                </p>
              ) : null}
              <p className="text-xs text-muted-foreground">
                Only public HTTP(S) destinations on ports 80/443 are allowed by default. Private, loopback and metadata addresses are blocked (SSRF protection).
              </p>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="monitor-method">Method</Label>
              <Select id="monitor-method" value={form.method} onChange={(e) => set("method", e.target.value as "GET" | "HEAD")}>
                <option value="GET">GET</option>
                <option value="HEAD">HEAD</option>
              </Select>
              {fieldError("method")}
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="monitor-interval">Interval (seconds)</Label>
              <Input
                id="monitor-interval"
                type="number"
                min={5}
                value={form.interval_seconds}
                onChange={(e) => set("interval_seconds", e.target.value)}
                required
              />
              {fieldError("interval_seconds")}
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="monitor-timeout">Timeout (ms)</Label>
              <Input
                id="monitor-timeout"
                type="number"
                min={100}
                value={form.timeout_ms}
                onChange={(e) => set("timeout_ms", e.target.value)}
                required
              />
              {fieldError("timeout_ms")}
            </div>
            <div className="grid grid-cols-2 gap-3">
              <div className="space-y-1.5">
                <Label htmlFor="status-min">Expected status min</Label>
                <Input
                  id="status-min"
                  type="number"
                  min={100}
                  max={599}
                  value={form.expected_status_min}
                  onChange={(e) => set("expected_status_min", e.target.value)}
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="status-max">Expected status max</Label>
                <Input
                  id="status-max"
                  type="number"
                  min={100}
                  max={599}
                  value={form.expected_status_max}
                  onChange={(e) => set("expected_status_max", e.target.value)}
                />
              </div>
            </div>
            {fieldError("expected_status_min")}
            <div className="space-y-1.5">
              <Label htmlFor="failure-threshold">Failure threshold</Label>
              <Input
                id="failure-threshold"
                type="number"
                min={1}
                max={100}
                value={form.failure_threshold}
                onChange={(e) => set("failure_threshold", e.target.value)}
              />
              {fieldError("failure_threshold")}
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="recovery-threshold">Recovery threshold</Label>
              <Input
                id="recovery-threshold"
                type="number"
                min={1}
                max={100}
                value={form.recovery_threshold}
                onChange={(e) => set("recovery_threshold", e.target.value)}
              />
              {fieldError("recovery_threshold")}
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="tls-warn">TLS expiry warning (days)</Label>
              <Input
                id="tls-warn"
                type="number"
                min={0}
                max={365}
                value={form.tls_warn_days}
                onChange={(e) => set("tls_warn_days", e.target.value)}
              />
              {fieldError("tls_warn_days")}
            </div>
            <div className="flex items-center justify-between rounded-md border p-3">
              <div>
                <Label htmlFor="follow-redirects">Follow redirects</Label>
                <p className="text-xs text-muted-foreground">Max 3 hops; every hop is validated.</p>
              </div>
              <Switch id="follow-redirects" checked={form.follow_redirects} onCheckedChange={(v) => set("follow_redirects", v)} />
            </div>
          </div>

          <div className="space-y-2">
            <Label>Alert channels</Label>
            {channels.length === 0 ? (
              <p className="text-xs text-muted-foreground">No notification channels configured yet. You can bind them later in Alerts.</p>
            ) : (
              <div className="grid gap-2 sm:grid-cols-2">
                {channels.map((ch) => (
                  <label key={ch.id} className="flex cursor-pointer items-center gap-2 rounded-md border p-2.5 text-sm">
                    <input
                      type="checkbox"
                      className="h-4 w-4 accent-[hsl(var(--primary))]"
                      checked={form.channel_ids.includes(ch.id)}
                      onChange={() => toggleChannel(ch.id)}
                    />
                    <span className="min-w-0">
                      <span className="block truncate font-medium">{ch.name}</span>
                      <span className="block truncate text-xs text-muted-foreground">
                        {ch.type.toUpperCase()} · {ch.enabled ? "enabled" : "disabled"}
                      </span>
                    </span>
                  </label>
                ))}
              </div>
            )}
            {fieldError("channel_ids")}
          </div>

          {error ? (
            <p className="rounded-md border border-destructive/40 bg-destructive/5 p-2.5 text-sm text-destructive" role="alert">
              {error}
            </p>
          ) : null}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={submitting}>
              {submitting ? "Saving…" : monitor ? "Save changes" : "Create monitor"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
