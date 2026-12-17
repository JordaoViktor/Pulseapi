"use client";

import * as React from "react";
import { QueryClient, useQueryClient } from "@tanstack/react-query";
import { api, wsURL } from "@/lib/api";

interface RealtimeContextValue {
  connected: boolean;
  lastEventAt: string | null;
}

const RealtimeContext = React.createContext<RealtimeContextValue>({ connected: false, lastEventAt: null });

export function invalidateForEvent(qc: QueryClient, event: { type?: string; monitor_id?: string; data?: Record<string, unknown> }) {
  const keys: string[][] = [];
  switch (event.type) {
    case "monitor.check.completed":
      keys.push(["overview"], ["monitors"], ["incidents"]);
      if (event.monitor_id) {
        keys.push(["monitor", event.monitor_id], ["metrics", event.monitor_id], ["checks", event.monitor_id]);
      }
      break;
    case "monitor.updated":
      keys.push(["overview"], ["monitors"], ["status-page"]);
      if (event.monitor_id) keys.push(["monitor", event.monitor_id], ["metrics", event.monitor_id]);
      break;
    case "incident.opened":
    case "incident.resolved":
      keys.push(["overview"], ["incidents"], ["monitors"]);
      if (event.monitor_id) keys.push(["monitor", event.monitor_id], ["metrics", event.monitor_id]);
      break;
    case "notification.updated":
      keys.push(["deliveries"], ["channels"], ["incidents"]);
      if (typeof event.data?.incident_id === "string") keys.push(["incident", event.data.incident_id]);
      break;
    default:
      keys.push(["overview"]);
  }
  for (const key of keys) {
    void qc.invalidateQueries({ queryKey: key });
  }
}

export function RealtimeProvider({ children, enabled }: { children: React.ReactNode; enabled: boolean }) {
  const qc = useQueryClient();
  const [connected, setConnected] = React.useState(false);
  const [lastEventAt, setLastEventAt] = React.useState<string | null>(null);

  React.useEffect(() => {
    if (!enabled || typeof window === "undefined") return;
    let ws: WebSocket | null = null;
    let closed = false;
    let attempt = 0;
    let timer: number | undefined;

    const connect = () => {
      if (closed) return;
      try {
        ws = new WebSocket(wsURL());
      } catch {
        schedule();
        return;
      }
      ws.onopen = () => {
        attempt = 0;
        setConnected(true);
        void qc.invalidateQueries();
      };
      ws.onmessage = (msg) => {
        try {
          const event = JSON.parse(String(msg.data));
          setLastEventAt(new Date().toISOString());
          invalidateForEvent(qc, event);
        } catch {
          // Ignore malformed events; polling fallback keeps data fresh.
        }
      };
      ws.onclose = () => {
        setConnected(false);
        if (!closed) schedule();
      };
      ws.onerror = () => {
        ws?.close();
      };
    };

    const schedule = () => {
      attempt += 1;
      const base = Math.min(30000, 1000 * Math.pow(2, Math.min(attempt, 5)));
      const delay = base + Math.random() * Math.min(1000, base * 0.2);
      timer = window.setTimeout(connect, delay);
    };

    connect();
    return () => {
      closed = true;
      if (timer) window.clearTimeout(timer);
      setConnected(false);
      ws?.close();
    };
  }, [enabled, qc]);

  const value = React.useMemo(() => ({ connected, lastEventAt }), [connected, lastEventAt]);
  return <RealtimeContext.Provider value={value}>{children}</RealtimeContext.Provider>;
}

export function useRealtimeState(): RealtimeContextValue {
  return React.useContext(RealtimeContext);
}

export { api };
