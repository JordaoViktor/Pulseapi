import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import { QueryClient } from "@tanstack/react-query";
import { UptimeTimeline } from "@/features/charts/uptime-timeline";
import { EmptyState, ErrorState } from "@/components/states";
import { invalidateForEvent } from "@/components/realtime-provider";
import type { MetricsBucket } from "@/lib/types";
import { ApiError } from "@/lib/api";

const buckets: MetricsBucket[] = [
  { start: "2026-01-01T00:00:00Z", completed: 1, success: 1, failed: 0, availability: 1, avg_latency_ms: 120, p95_latency_ms: 120 },
  { start: "2026-01-01T00:15:00Z", completed: 1, success: 0, failed: 1, availability: 0, avg_latency_ms: null, p95_latency_ms: null },
  { start: "2026-01-01T00:30:00Z", completed: 1, success: 1, failed: 1, availability: 0.5, avg_latency_ms: 90, p95_latency_ms: 90 },
  { start: "2026-01-01T00:45:00Z", completed: 0, success: 0, failed: 0, availability: null, avg_latency_ms: null, p95_latency_ms: null },
];

describe("UptimeTimeline", () => {
  it("provides an accessible text summary distinguishing no data from down", () => {
    render(<UptimeTimeline buckets={buckets} />);
    expect(screen.getByRole("img", { name: /1 operational, 1 degraded, 1 down, 1 periods without data/i })).toBeInTheDocument();
  });
});

describe("state components", () => {
  it("renders empty state text", () => {
    render(<EmptyState title="No monitors yet" description="Create one to begin." />);
    expect(screen.getByText("No monitors yet")).toBeInTheDocument();
    expect(screen.getByText("Create one to begin.")).toBeInTheDocument();
  });

  it("renders error message and request id", () => {
    const err = new ApiError(500, "internal_error", "Something failed safely.", undefined, "req-123");
    render(<ErrorState error={err} />);
    expect(screen.getByRole("alert")).toHaveTextContent("Something failed safely.");
    expect(screen.getByText(/req-123/)).toBeInTheDocument();
  });
});

describe("realtime invalidation", () => {
  it("invalidates monitor, metrics, checks and overview keys on check completion", () => {
    const qc = new QueryClient();
    const spy = vi.spyOn(qc, "invalidateQueries").mockResolvedValue();
    invalidateForEvent(qc, { type: "monitor.check.completed", monitor_id: "mon-1" });
    const keys = spy.mock.calls.map((call) => call[0]?.queryKey);
    expect(keys).toContainEqual(["overview"]);
    expect(keys).toContainEqual(["metrics", "mon-1"]);
    expect(keys).toContainEqual(["checks", "mon-1"]);
    expect(keys).toContainEqual(["monitor", "mon-1"]);
  });

  it("invalidates notification delivery query keys on notification updates", () => {
    const qc = new QueryClient();
    const spy = vi.spyOn(qc, "invalidateQueries").mockResolvedValue();
    invalidateForEvent(qc, { type: "notification.updated", data: { incident_id: "inc-9" } });
    const keys = spy.mock.calls.map((call) => call[0]?.queryKey);
    expect(keys).toContainEqual(["deliveries"]);
    expect(keys).toContainEqual(["incident", "inc-9"]);
  });
});
