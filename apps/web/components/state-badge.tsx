"use client";

import * as React from "react";
import {
  AlertTriangle,
  CheckCircle2,
  CircleDashed,
  Clock,
  PauseCircle,
  ShieldAlert,
  XCircle,
  type LucideIcon,
} from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { stateMeta } from "@/lib/utils";

const icons: Record<string, LucideIcon> = {
  operational: CheckCircle2,
  degraded: AlertTriangle,
  down: XCircle,
  paused: PauseCircle,
  pending: CircleDashed,
  no_data: CircleDashed,
  warning: ShieldAlert,
  neutral: Clock,
};

export function StateBadge({ state, className }: { state: string; className?: string }) {
  const meta = stateMeta(state);
  const Icon = state === "operational" ? CheckCircle2 : state === "degraded" ? AlertTriangle : state === "down" ? XCircle : state === "paused" ? PauseCircle : CircleDashed;
  return (
    <Badge tone={meta.tone} className={className} title={meta.description}>
      <Icon className="h-3 w-3" aria-hidden="true" />
      {meta.label}
    </Badge>
  );
}

export function DeliveryBadge({ status }: { status: string }) {
  const tone = status === "sent" ? "success" : status === "pending" ? "warning" : status === "dead" ? "danger" : "danger";
  const label = status === "sent" ? "Sent" : status === "pending" ? "Pending" : status === "dead" ? "Dead" : status === "failed" ? "Failed" : status;
  const Icon = status === "sent" ? CheckCircle2 : status === "pending" ? Clock : AlertTriangle;
  return (
    <Badge tone={tone}>
      <Icon className="h-3 w-3" aria-hidden="true" />
      {label}
    </Badge>
  );
}

export { icons };
