"use client";

import * as React from "react";
import { useQueryClient } from "@tanstack/react-query";
import { api, ApiError } from "@/lib/api";
import type { Channel, ChannelConfig } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input, Select } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";

export function ChannelFormDialog({
  open,
  onOpenChange,
  channel,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  channel?: Channel | null;
}) {
  const qc = useQueryClient();
  const [type, setType] = React.useState<"smtp" | "slack" | "discord">("smtp");
  const [name, setName] = React.useState("");
  const [enabled, setEnabled] = React.useState(true);
  const [recipients, setRecipients] = React.useState("");
  const [subjectPrefix, setSubjectPrefix] = React.useState("");
  const [webhookURL, setWebhookURL] = React.useState("");
  const [fieldErrors, setFieldErrors] = React.useState<Record<string, string>>({});
  const [error, setError] = React.useState<string | null>(null);
  const [submitting, setSubmitting] = React.useState(false);

  React.useEffect(() => {
    if (open) {
      setType(channel?.type ?? "smtp");
      setName(channel?.name ?? "");
      setEnabled(channel?.enabled ?? true);
      setRecipients("");
      setSubjectPrefix("");
      setWebhookURL("");
      setFieldErrors({});
      setError(null);
    }
  }, [open, channel]);

  const submit = async (event: React.FormEvent) => {
    event.preventDefault();
    setSubmitting(true);
    setError(null);
    setFieldErrors({});

    let config: ChannelConfig | undefined;
    if (type === "smtp") {
      const to = recipients
        .split(/[,\n]/)
        .map((s) => s.trim())
        .filter(Boolean);
      if (to.length > 0 || !channel) {
        config = { to, subject_prefix: subjectPrefix.trim() || undefined };
      }
    } else if (webhookURL.trim() || !channel) {
      config = { webhook_url: webhookURL.trim() };
    }

    try {
      if (channel) {
        const payload: Record<string, unknown> = { type, name: name.trim(), enabled };
        if (config) payload.config = config;
        await api.updateChannel(channel.id, payload);
      } else {
        await api.createChannel({ type, name: name.trim(), enabled, config: config as ChannelConfig });
      }
      await qc.invalidateQueries({ queryKey: ["channels"] });
      onOpenChange(false);
    } catch (err) {
      if (err instanceof ApiError) {
        setError(err.message);
        if (err.fields) setFieldErrors(err.fields);
      } else {
        setError("Unable to save channel.");
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{channel ? "Edit notification channel" : "New notification channel"}</DialogTitle>
          <DialogDescription>
            Channel credentials are encrypted at rest with AES-GCM and never displayed back in full. SMTP uses the operator-configured mail server (Mailpit locally).
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={submit} className="space-y-4">
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="space-y-1.5">
              <Label htmlFor="channel-type">Type</Label>
              <Select id="channel-type" value={type} onChange={(e) => setType(e.target.value as "smtp" | "slack" | "discord")}>
                <option value="smtp">SMTP email</option>
                <option value="slack">Slack webhook</option>
                <option value="discord">Discord webhook</option>
              </Select>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="channel-name">Name</Label>
              <Input id="channel-name" value={name} onChange={(e) => setName(e.target.value)} required maxLength={80} />
              {fieldErrors.name ? <p className="text-xs text-destructive">{fieldErrors.name}</p> : null}
            </div>
          </div>

          {type === "smtp" ? (
            <>
              <div className="space-y-1.5">
                <Label htmlFor="channel-recipients">Recipients</Label>
                <Input
                  id="channel-recipients"
                  value={recipients}
                  onChange={(e) => setRecipients(e.target.value)}
                  placeholder={channel ? "Leave blank to keep existing recipients" : "ops@example.test, oncall@example.test"}
                  required={!channel}
                />
                <p className="text-xs text-muted-foreground">Comma-separated, up to 10 addresses.</p>
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="channel-prefix">Subject prefix (optional)</Label>
                <Input id="channel-prefix" value={subjectPrefix} onChange={(e) => setSubjectPrefix(e.target.value)} maxLength={60} placeholder="PulseAPI" />
              </div>
              {fieldErrors.config ? <p className="text-xs text-destructive">{fieldErrors.config}</p> : null}
            </>
          ) : (
            <div className="space-y-1.5">
              <Label htmlFor="channel-webhook">Webhook URL</Label>
              <Input
                id="channel-webhook"
                value={webhookURL}
                onChange={(e) => setWebhookURL(e.target.value)}
                placeholder={type === "slack" ? "https://hooks.slack.com/services/…" : "https://discord.com/api/webhooks/…"}
                required={!channel}
                spellCheck={false}
              />
              <p className="text-xs text-muted-foreground">
                Must be HTTPS on {type === "slack" ? "hooks.slack.com/services/…" : "discord.com/api/webhooks/…"}. Other destinations are rejected to prevent SSRF.
              </p>
              {fieldErrors.config ? <p className="text-xs text-destructive">{fieldErrors.config}</p> : null}
            </div>
          )}

          <div className="flex items-center justify-between rounded-md border p-3">
            <div>
              <Label htmlFor="channel-enabled">Enabled</Label>
              <p className="text-xs text-muted-foreground">Disabled channels are not included in new alert deliveries.</p>
            </div>
            <Switch id="channel-enabled" checked={enabled} onCheckedChange={setEnabled} />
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
              {submitting ? "Saving…" : channel ? "Save channel" : "Create channel"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
