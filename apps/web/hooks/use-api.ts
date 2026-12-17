"use client";

import {
  useInfiniteQuery,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { api } from "@/lib/api";
import type { WindowKey } from "@/lib/types";
import { useRealtimeState } from "@/components/realtime-provider";

function usePollingInterval() {
  const { connected } = useRealtimeState();
  return connected ? false : 10000;
}

export function useSession() {
  return useQuery({
    queryKey: ["session"],
    queryFn: api.getSession,
    retry: false,
    staleTime: 30000,
    refetchInterval: false,
  });
}

export function useOverview(window: WindowKey) {
  const interval = usePollingInterval();
  return useQuery({
    queryKey: ["overview", window],
    queryFn: () => api.getOverview(window),
    refetchInterval: interval,
  });
}

export function useMonitors(params: { search?: string; state?: string } = {}) {
  const interval = usePollingInterval();
  return useQuery({
    queryKey: ["monitors", params.search ?? "", params.state ?? ""],
    queryFn: () => api.listMonitors(params),
    refetchInterval: interval,
  });
}

export function useMonitor(id: string) {
  const interval = usePollingInterval();
  return useQuery({
    queryKey: ["monitor", id],
    queryFn: () => api.getMonitor(id),
    refetchInterval: interval,
  });
}

export function useMonitorMetrics(id: string, window: WindowKey) {
  const interval = usePollingInterval();
  return useQuery({
    queryKey: ["metrics", id, window],
    queryFn: () => api.getMonitorMetrics(id, window),
    refetchInterval: interval,
  });
}

export function useChecks(id: string) {
  return useInfiniteQuery({
    queryKey: ["checks", id],
    queryFn: ({ pageParam }) => api.listChecks(id, pageParam || undefined, 25),
    initialPageParam: "",
    getNextPageParam: (last) => last.next_cursor || undefined,
  });
}

export function useIncidents(params: { state?: string; monitorId?: string } = {}) {
  const interval = usePollingInterval();
  return useQuery({
    queryKey: ["incidents", params.state ?? "all", params.monitorId ?? ""],
    queryFn: () => api.listIncidents({ state: params.state, monitor_id: params.monitorId, limit: 100 }),
    refetchInterval: interval,
  });
}

export function useIncident(id: string | null) {
  return useQuery({
    queryKey: ["incident", id],
    queryFn: () => api.getIncident(id as string),
    enabled: Boolean(id),
  });
}

export function useChannels() {
  const interval = usePollingInterval();
  return useQuery({
    queryKey: ["channels"],
    queryFn: api.listChannels,
    refetchInterval: interval,
  });
}

export function useDeliveries() {
  const interval = usePollingInterval();
  return useQuery({
    queryKey: ["deliveries"],
    queryFn: () => api.listDeliveries(50),
    refetchInterval: interval,
  });
}

export function useStatusPage() {
  return useQuery({ queryKey: ["status-page"], queryFn: api.getStatusPage });
}

export function usePublicStatus(slug: string) {
  return useQuery({
    queryKey: ["public-status", slug],
    queryFn: () => api.getPublicStatus(slug),
    refetchInterval: 15000,
    retry: false,
  });
}

export function useInvalidate() {
  const qc = useQueryClient();
  return {
    monitors: () => qc.invalidateQueries({ queryKey: ["monitors"] }),
    monitor: (id: string) => qc.invalidateQueries({ queryKey: ["monitor", id] }),
    overview: () => qc.invalidateQueries({ queryKey: ["overview"] }),
    metrics: (id?: string) =>
      qc.invalidateQueries({ queryKey: id ? ["metrics", id] : ["metrics"] }),
    incidents: () => qc.invalidateQueries({ queryKey: ["incidents"] }),
    channels: () => qc.invalidateQueries({ queryKey: ["channels"] }),
    deliveries: () => qc.invalidateQueries({ queryKey: ["deliveries"] }),
  };
}
