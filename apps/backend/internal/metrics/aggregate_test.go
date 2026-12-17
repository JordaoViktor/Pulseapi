package metrics

import (
	"testing"
	"time"
)

func TestParseWindow(t *testing.T) {
	for _, key := range []string{"1h", "24h", "7d", "30d"} {
		if _, err := ParseWindow(key); err != nil {
			t.Errorf("expected %s valid: %v", key, err)
		}
	}
	if _, err := ParseWindow("5m"); err == nil {
		t.Fatal("expected invalid window rejected")
	}
}

func TestAggregateNoDataIsDistinctFromZero(t *testing.T) {
	w, _ := ParseWindow("1h")
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	m := Aggregate(nil, w, now)
	if !m.NoData || m.Completed != 0 || m.Availability != nil || m.LatencyP50Ms != nil {
		t.Fatalf("expected no-data semantics, got %+v", m)
	}
	if len(m.Buckets) != 60 {
		t.Fatalf("expected 60 one-minute buckets, got %d", len(m.Buckets))
	}
	for _, b := range m.Buckets {
		if b.Availability != nil || b.Completed != 0 {
			t.Fatalf("empty bucket must be nil/zero: %+v", b)
		}
	}
}

func TestAggregateAvailabilityPercentilesAndManualExclusion(t *testing.T) {
	w, _ := ParseWindow("1h")
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	samples := []Sample{
		{ScheduledAt: now.Add(-50 * time.Minute), LatencyMs: 100, Success: true, Source: "scheduled"},
		{ScheduledAt: now.Add(-40 * time.Minute), LatencyMs: 200, Success: true, Source: "scheduled"},
		{ScheduledAt: now.Add(-30 * time.Minute), LatencyMs: 300, Success: true, Source: "scheduled"},
		{ScheduledAt: now.Add(-20 * time.Minute), LatencyMs: 900, Success: false, ErrorCode: "timeout", Source: "scheduled"},
		{ScheduledAt: now.Add(-10 * time.Minute), LatencyMs: 400, Success: true, Source: "scheduled"},
		// Manual checks must not affect scheduled availability/latency.
		{ScheduledAt: now.Add(-5 * time.Minute), LatencyMs: 10, Success: false, ErrorCode: "network", Source: "manual"},
		// Outside window.
		{ScheduledAt: now.Add(-2 * time.Hour), LatencyMs: 50, Success: true, Source: "scheduled"},
	}
	m := Aggregate(samples, w, now)
	if m.Completed != 5 || m.Successful != 4 || m.Failed != 1 {
		t.Fatalf("unexpected counts: %+v", m)
	}
	if m.Availability == nil || *m.Availability != 0.8 {
		t.Fatalf("expected availability 0.8, got %v", m.Availability)
	}
	if m.LatencyMeanMs == nil || *m.LatencyMeanMs != 250 {
		t.Fatalf("expected mean 250, got %v", m.LatencyMeanMs)
	}
	// sorted latencies: 100 200 300 400 -> nearest-rank p50=200, p95=400
	if *m.LatencyP50Ms != 200 || *m.LatencyP95Ms != 400 {
		t.Fatalf("unexpected percentiles p50=%v p95=%v", *m.LatencyP50Ms, *m.LatencyP95Ms)
	}
	if m.ErrorCategories["timeout"] != 1 || m.ErrorCategories["network"] != 0 {
		t.Fatalf("unexpected error categories: %+v", m.ErrorCategories)
	}
	var populated, empty int
	for _, b := range m.Buckets {
		if b.Completed > 0 {
			populated++
		} else {
			empty++
		}
	}
	if populated != 5 || empty != 55 {
		t.Fatalf("expected 5 populated and 55 empty buckets, got %d/%d", populated, empty)
	}
}

func TestAggregateAllFailedHasNilLatency(t *testing.T) {
	w, _ := ParseWindow("24h")
	now := time.Now().UTC()
	m := Aggregate([]Sample{{ScheduledAt: now.Add(-time.Minute), Success: false, ErrorCode: "dns", Source: "scheduled"}}, w, now)
	if m.Availability == nil || *m.Availability != 0 {
		t.Fatalf("expected 0 availability, got %v", m.Availability)
	}
	if m.LatencyMeanMs != nil || m.LatencyP50Ms != nil || m.LatencyP95Ms != nil {
		t.Fatalf("expected nil latency with no successful probes: %+v", m)
	}
}

func TestExpectedChecksAndCoverage(t *testing.T) {
	w, _ := ParseWindow("24h")
	now := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	created := now.Add(-24 * time.Hour)
	if got := ExpectedChecks(created, now, w, 60); got != 1440 {
		t.Fatalf("expected 1440 checks, got %d", got)
	}
	if got := ExpectedChecks(now.Add(-30*time.Minute), now, w, 60); got != 30 {
		t.Fatalf("expected creation-bounded 30 checks, got %d", got)
	}
	m := Metrics{Completed: 720}
	SetCoverage(&m, 1440)
	if m.Coverage == nil || *m.Coverage != 0.5 || m.MissedChecks != 720 {
		t.Fatalf("unexpected coverage: %+v", m)
	}
}
