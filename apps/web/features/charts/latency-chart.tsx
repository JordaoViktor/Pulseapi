"use client";

import { Area, AreaChart, CartesianGrid, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import type { MetricsBucket } from "@/lib/types";
import { formatMs, formatTimeShort } from "@/lib/utils";
import { EmptyState } from "@/components/states";

interface ChartPoint {
  time: string;
  avg: number | null;
  p95: number | null;
}

export function LatencyChart({ buckets, windowKey }: { buckets: MetricsBucket[]; windowKey: string }) {
  const allData: ChartPoint[] = buckets.map((b) => ({
    time: formatTimeShort(b.start),
    avg: b.avg_latency_ms,
    p95: b.p95_latency_ms,
  }));
  const first = allData.findIndex((d) => d.avg !== null || d.p95 !== null);
  const last = allData.reduce((acc, d, i) => (d.avg !== null || d.p95 !== null ? i : acc), -1);
  // Zoom the chart to the populated range so new monitors do not render a nearly empty 1h/24h axis.
  const data = first >= 0 && last >= first ? allData.slice(first, last + 1) : allData;
  const withData = first >= 0;
  const successfulBuckets = buckets.filter((b) => b.success > 0);
  const totalSuccess = buckets.reduce((sum, b) => sum + b.success, 0);
  if (!withData) {
    return <EmptyState title="No latency data" description={`No successful scheduled probes were recorded in the ${windowKey} window.`} />;
  }
  const summary = `Latency chart for the ${windowKey} window: ${totalSuccess} successful probes across ${successfulBuckets.length} populated buckets (chart zoomed to the populated buckets).`;

  return (
    <figure className="space-y-2" aria-label={summary}>
      <div className="h-64 w-full" role="img" aria-label={summary}>
        <ResponsiveContainer width="100%" height="100%">
          <AreaChart data={data} margin={{ top: 8, right: 16, left: 0, bottom: 0 }}>
            <CartesianGrid strokeDasharray="3 3" className="stroke-border" />
            <XAxis dataKey="time" tick={{ fontSize: 11 }} minTickGap={30} stroke="currentColor" className="text-muted-foreground" />
            <YAxis
              tick={{ fontSize: 11 }}
              width={56}
              stroke="currentColor"
              className="text-muted-foreground"
              tickFormatter={(v) => formatMs(Number(v))}
            />
            <Tooltip
              contentStyle={{
                background: "hsl(var(--card))",
                border: "1px solid hsl(var(--border))",
                borderRadius: 8,
                color: "hsl(var(--card-foreground))",
                fontSize: 12,
              }}
              formatter={(value, name) => [formatMs(Number(value)), name === "p95" ? "p95 latency" : "Average latency"]}
            />
            <Area
              type="monotone"
              dataKey="avg"
              stroke="#3b82f6"
              fill="#3b82f6"
              fillOpacity={0.12}
              strokeWidth={2}
              connectNulls={false}
              isAnimationActive={false}
              dot={{ r: 3, strokeWidth: 0, fill: "#3b82f6" }}
              activeDot={{ r: 4 }}
              name="avg"
            />
            <Area
              type="monotone"
              dataKey="p95"
              stroke="#f59e0b"
              fill="none"
              strokeWidth={1.5}
              strokeDasharray="4 3"
              connectNulls={false}
              isAnimationActive={false}
              dot={{ r: 3, strokeWidth: 0, fill: "#f59e0b" }}
              name="p95"
            />
          </AreaChart>
        </ResponsiveContainer>
      </div>
      <figcaption className="text-xs text-muted-foreground">{summary}</figcaption>
    </figure>
  );
}
