import { describe, expect, it } from "vitest";
import {
  errorCategoryLabel,
  formatDuration,
  formatMs,
  formatPercent,
  hasSensitiveQuery,
  maskURL,
  stateMeta,
} from "@/lib/utils";

describe("format helpers", () => {
  it("renders no-data availability as N/A rather than 0%", () => {
    expect(formatPercent(null)).toBe("N/A");
    expect(formatPercent(undefined)).toBe("N/A");
    expect(formatPercent(0)).toBe("0.00%");
    expect(formatPercent(0.995)).toBe("99.50%");
  });

  it("formats latency and durations", () => {
    expect(formatMs(null)).toBe("N/A");
    expect(formatMs(142)).toBe("142 ms");
    expect(formatMs(1500)).toBe("1.50 s");
    expect(formatDuration(45)).toBe("45s");
    expect(formatDuration(125)).toBe("2m 5s");
    expect(formatDuration(3725)).toBe("1h 2m");
    expect(formatDuration(null)).toBe("Ongoing");
  });

  it("maps monitor states to text labels and tones", () => {
    expect(stateMeta("operational")).toMatchObject({ label: "Operational", tone: "success" });
    expect(stateMeta("degraded")).toMatchObject({ label: "Degraded", tone: "warning" });
    expect(stateMeta("down")).toMatchObject({ label: "Down", tone: "danger" });
    expect(stateMeta("paused")).toMatchObject({ label: "Paused", tone: "muted" });
    expect(stateMeta("pending")).toMatchObject({ label: "Pending" });
    expect(stateMeta("no_data")).toMatchObject({ label: "No data" });
  });

  it("maps error categories", () => {
    expect(errorCategoryLabel("dns")).toBe("DNS failure");
    expect(errorCategoryLabel("unexpected_status")).toBe("Unexpected status");
    expect(errorCategoryLabel("rejected_target")).toBe("Blocked target");
    expect(errorCategoryLabel(null)).toBe("—");
    expect(errorCategoryLabel("custom_error")).toBe("custom error");
  });

  it("warns about sensitive query parameters and masks query strings", () => {
    expect(hasSensitiveQuery("https://api.example.com/health?token=abc")).toBe(true);
    expect(hasSensitiveQuery("https://api.example.com/health?page=1")).toBe(false);
    expect(maskURL("https://api.example.com/health?token=abc")).toBe("https://api.example.com/health");
  });
});
