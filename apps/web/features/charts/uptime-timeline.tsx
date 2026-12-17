import type { MetricsBucket } from "@/lib/types";
import { formatDateTime, formatMs, formatPercent } from "@/lib/utils";

function bucketClass(bucket: MetricsBucket): string {
  if (bucket.completed === 0) return "bg-muted";
  if (bucket.failed === 0) return "bg-success";
  if (bucket.success === 0) return "bg-destructive";
  return "bg-warning";
}

function bucketLabel(bucket: MetricsBucket): string {
  if (bucket.completed === 0) return "No data";
  if (bucket.failed === 0) return "Operational";
  if (bucket.success === 0) return "Down";
  return "Degraded";
}

export function UptimeTimeline({ buckets }: { buckets: MetricsBucket[] }) {
  const counts = buckets.reduce(
    (acc, b) => {
      const key = bucketLabel(b);
      acc[key] = (acc[key] ?? 0) + 1;
      return acc;
    },
    {} as Record<string, number>,
  );
  const summary = `Status history: ${counts["Operational"] ?? 0} operational, ${counts["Degraded"] ?? 0} degraded, ${counts["Down"] ?? 0} down, ${counts["No data"] ?? 0} periods without data.`;
  return (
    <div className="space-y-2">
      <div className="flex h-10 w-full items-stretch gap-0.5 overflow-hidden rounded-md" role="img" aria-label={summary}>
        {buckets.map((b) => (
          <div
            key={b.start}
            className={`min-w-[2px] flex-1 rounded-[2px] ${bucketClass(b)}`}
            title={`${formatDateTime(b.start)} — ${bucketLabel(b)}${b.completed > 0 ? `, availability ${formatPercent(b.availability)}, ${b.completed} checks, avg ${formatMs(b.avg_latency_ms)}` : ""}`}
          />
        ))}
      </div>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
        <span className="inline-flex items-center gap-1.5">
          <span className="h-2.5 w-2.5 rounded-sm bg-success" aria-hidden="true" /> Operational
        </span>
        <span className="inline-flex items-center gap-1.5">
          <span className="h-2.5 w-2.5 rounded-sm bg-warning" aria-hidden="true" /> Degraded
        </span>
        <span className="inline-flex items-center gap-1.5">
          <span className="h-2.5 w-2.5 rounded-sm bg-destructive" aria-hidden="true" /> Down
        </span>
        <span className="inline-flex items-center gap-1.5">
          <span className="h-2.5 w-2.5 rounded-sm bg-muted ring-1 ring-border" aria-hidden="true" /> No data
        </span>
      </div>
      <p className="sr-only">{summary}</p>
    </div>
  );
}
