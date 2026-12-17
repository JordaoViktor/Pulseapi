"use client";

import * as React from "react";
import { ExternalLink, Save } from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import { api, ApiError } from "@/lib/api";
import type { StatusPageView } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { ErrorState, LoadingState } from "@/components/states";
import { useMonitors, useStatusPage } from "@/hooks/use-api";

export default function StatusPageSettings() {
  const qc = useQueryClient();
  const statusQuery = useStatusPage();
  const monitorsQuery = useMonitors({});
  const [slug, setSlug] = React.useState("");
  const [title, setTitle] = React.useState("Service Status");
  const [enabled, setEnabled] = React.useState(false);
  const [selected, setSelected] = React.useState<Record<string, string>>({});
  const [initialized, setInitialized] = React.useState(false);
  const [fieldErrors, setFieldErrors] = React.useState<Record<string, string>>({});
  const [notice, setNotice] = React.useState<{ tone: "success" | "danger"; text: string } | null>(null);
  const [saving, setSaving] = React.useState(false);

  React.useEffect(() => {
    if (initialized || !statusQuery.data) return;
    const page = statusQuery.data;
    setSlug(page.slug);
    setTitle(page.title || "Service Status");
    setEnabled(page.enabled);
    const map: Record<string, string> = {};
    for (const m of page.monitors) map[m.monitor_id] = m.label;
    setSelected(map);
    setInitialized(true);
  }, [statusQuery.data, initialized]);

  const monitors = monitorsQuery.data?.items ?? [];

  const toggleMonitor = (id: string, fallbackLabel: string, checked: boolean) => {
    setSelected((prev) => {
      const next = { ...prev };
      if (checked) next[id] = prev[id] ?? fallbackLabel;
      else delete next[id];
      return next;
    });
  };

  const save = async (event: React.FormEvent) => {
    event.preventDefault();
    setSaving(true);
    setNotice(null);
    setFieldErrors({});
    try {
      const body = {
        slug: slug.trim().toLowerCase(),
        title: title.trim(),
        enabled,
        monitors: monitors.filter((m) => selected[m.id] !== undefined).map((m) => ({ monitor_id: m.id, label: (selected[m.id] ?? m.name).trim() })),
      };
      const saved: StatusPageView = await api.updateStatusPage(body);
      await qc.invalidateQueries({ queryKey: ["status-page"] });
      setSlug(saved.slug);
      setNotice({ tone: "success", text: saved.enabled ? `Published at /status/${saved.slug}.` : "Status page saved (disabled)." });
    } catch (err) {
      if (err instanceof ApiError) {
        setNotice({ tone: "danger", text: err.message });
        if (err.fields) setFieldErrors(err.fields);
      } else {
        setNotice({ tone: "danger", text: "Unable to save status page settings." });
      }
    } finally {
      setSaving(false);
    }
  };

  if (statusQuery.isLoading) {
    return <LoadingState label="Loading status page settings…" />;
  }
  if (statusQuery.isError) {
    return <ErrorState error={statusQuery.error} onRetry={() => void statusQuery.refetch()} />;
  }

  return (
    <div className="space-y-5">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight">Public status page</h1>
        <p className="text-sm text-muted-foreground">
          Optionally publish selected monitors with safe labels. Public data never includes target URLs, headers, private metadata or raw error messages.
        </p>
      </div>

      <form onSubmit={save} className="space-y-5">
        <Card>
          <CardHeader>
            <CardTitle>Publication settings</CardTitle>
            <CardDescription>The page slug is part of the public URL and must be lowercase letters, digits or hyphens.</CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="grid gap-4 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="status-slug">Slug</Label>
                <Input id="status-slug" value={slug} onChange={(e) => setSlug(e.target.value)} placeholder="demo-status" required />
                {fieldErrors.slug ? <p className="text-xs text-destructive">{fieldErrors.slug}</p> : null}
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="status-title">Title</Label>
                <Input id="status-title" value={title} onChange={(e) => setTitle(e.target.value)} required maxLength={120} />
                {fieldErrors.title ? <p className="text-xs text-destructive">{fieldErrors.title}</p> : null}
              </div>
            </div>
            <div className="flex items-center justify-between rounded-md border p-3">
              <div>
                <Label htmlFor="status-enabled">Publish status page</Label>
                <p className="text-xs text-muted-foreground">When enabled, /status/{slug || "slug"} is readable without authentication.</p>
              </div>
              <Switch id="status-enabled" checked={enabled} onCheckedChange={setEnabled} />
            </div>
            {enabled && slug ? (
              <p className="text-sm">
                Public URL:{" "}
                <a href={`/status/${slug}`} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 font-medium text-primary hover:underline">
                  /status/{slug} <ExternalLink className="h-3.5 w-3.5" aria-hidden="true" />
                </a>
              </p>
            ) : null}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>Published monitors</CardTitle>
            <CardDescription>Only checked monitors are exposed. Edit labels to hide internal names.</CardDescription>
          </CardHeader>
          <CardContent>
            {monitorsQuery.isLoading ? (
              <LoadingState />
            ) : monitors.length === 0 ? (
              <p className="text-sm text-muted-foreground">Create a monitor first.</p>
            ) : (
              <div className="space-y-2">
                {monitors.map((m) => {
                  const checked = selected[m.id] !== undefined;
                  return (
                    <div key={m.id} className="flex flex-col gap-2 rounded-md border p-3 sm:flex-row sm:items-center sm:justify-between">
                      <label className="flex min-w-0 cursor-pointer items-center gap-2 text-sm">
                        <input
                          type="checkbox"
                          className="h-4 w-4 accent-[hsl(var(--primary))]"
                          checked={checked}
                          onChange={(e) => toggleMonitor(m.id, m.name, e.target.checked)}
                        />
                        <span className="min-w-0">
                          <span className="block truncate font-medium">{m.name}</span>
                          <span className="block truncate font-mono text-xs text-muted-foreground">{m.method} {m.url}</span>
                        </span>
                      </label>
                      <div className="sm:w-64">
                        <Label htmlFor={`label-${m.id}`} className="sr-only">
                          Public label for {m.name}
                        </Label>
                        <Input
                          id={`label-${m.id}`}
                          disabled={!checked}
                          value={selected[m.id] ?? ""}
                          maxLength={80}
                          placeholder="Public label"
                          onChange={(e) => setSelected((prev) => ({ ...prev, [m.id]: e.target.value }))}
                        />
                      </div>
                    </div>
                  );
                })}
                {fieldErrors.monitors ? <p className="text-xs text-destructive">{fieldErrors.monitors}</p> : null}
              </div>
            )}
          </CardContent>
        </Card>

        {notice ? (
          <p
            className={`rounded-md border p-3 text-sm ${notice.tone === "success" ? "border-success/40 bg-success/10 text-success" : "border-destructive/40 bg-destructive/5 text-destructive"}`}
            role="status"
          >
            {notice.text}
          </p>
        ) : null}

        <div className="flex justify-end">
          <Button type="submit" disabled={saving}>
            <Save className="h-4 w-4" aria-hidden="true" />
            {saving ? "Saving…" : "Save status page"}
          </Button>
        </div>
      </form>
    </div>
  );
}
