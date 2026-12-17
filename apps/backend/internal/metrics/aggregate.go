package metrics

import (
	"fmt"
	"math"
	"sort"
	"time"
)

type Window struct {
	Key      string
	Duration time.Duration
	Bucket   time.Duration
}

func ParseWindow(raw string) (Window, error) {
	switch raw {
	case "1h":
		return Window{Key: "1h", Duration: time.Hour, Bucket: time.Minute}, nil
	case "24h":
		return Window{Key: "24h", Duration: 24 * time.Hour, Bucket: 15 * time.Minute}, nil
	case "7d":
		return Window{Key: "7d", Duration: 7 * 24 * time.Hour, Bucket: 2 * time.Hour}, nil
	case "30d":
		return Window{Key: "30d", Duration: 30 * 24 * time.Hour, Bucket: 12 * time.Hour}, nil
	default:
		return Window{}, fmt.Errorf("window must be one of 1h, 24h, 7d, 30d")
	}
}

type Sample struct {
	ScheduledAt time.Time
	StartedAt   time.Time
	LatencyMs   int
	Success     bool
	ErrorCode   string
	Source      string
}

type Bucket struct {
	Start        time.Time `json:"start"`
	Completed    int       `json:"completed"`
	Success      int       `json:"success"`
	Failed       int       `json:"failed"`
	Availability *float64  `json:"availability"`
	AvgLatencyMs *float64  `json:"avg_latency_ms"`
	P95LatencyMs *int      `json:"p95_latency_ms"`
}

type Metrics struct {
	Window          string         `json:"window"`
	From            time.Time      `json:"from"`
	To              time.Time      `json:"to"`
	NoData          bool           `json:"no_data"`
	Completed       int            `json:"completed"`
	Successful      int            `json:"successful"`
	Failed          int            `json:"failed"`
	Availability    *float64       `json:"availability"`
	LatencyMeanMs   *float64       `json:"latency_mean_ms"`
	LatencyP50Ms    *int           `json:"latency_p50_ms"`
	LatencyP95Ms    *int           `json:"latency_p95_ms"`
	ExpectedChecks  int            `json:"expected_checks"`
	Coverage        *float64       `json:"coverage"`
	MissedChecks    int            `json:"missed_checks"`
	ErrorCategories map[string]int `json:"error_categories"`
	Buckets         []Bucket       `json:"buckets"`
}

// ExpectedChecks estimates how many scheduled checks should have completed in the window,
// bounded by the monitor creation time. Missed slots are never fabricated as results.
func ExpectedChecks(monitorCreatedAt, now time.Time, window Window, intervalSeconds int) int {
	if intervalSeconds <= 0 {
		return 0
	}
	from := now.Add(-window.Duration)
	if monitorCreatedAt.After(from) {
		from = monitorCreatedAt
	}
	if !from.Before(now) {
		return 0
	}
	return int(now.Sub(from).Seconds()) / intervalSeconds
}

// Aggregate computes exact availability and latency percentiles from raw scheduled samples.
// Availability = successful completed scheduled probes / completed scheduled probes; manual
// checks are excluded. Percentiles use nearest-rank over successful probe latencies.
func Aggregate(samples []Sample, window Window, now time.Time) Metrics {
	to := now.UTC()
	from := to.Add(-window.Duration)
	m := Metrics{
		Window:          window.Key,
		From:            from,
		To:              to,
		ErrorCategories: map[string]int{},
		Buckets:         []Bucket{},
	}

	bucketCount := int(window.Duration / window.Bucket)
	if bucketCount < 1 {
		bucketCount = 1
	}
	buckets := make([]bucketAccum, bucketCount)
	for i := range buckets {
		buckets[i].start = from.Add(time.Duration(i) * window.Bucket)
	}

	var latencies []int
	for _, s := range samples {
		if s.Source != "" && s.Source != "scheduled" {
			continue
		}
		if s.ScheduledAt.Before(from) || s.ScheduledAt.After(to) {
			continue
		}
		m.Completed++
		if s.Success {
			m.Successful++
			latencies = append(latencies, s.LatencyMs)
		} else {
			m.Failed++
			code := s.ErrorCode
			if code == "" {
				code = "unknown"
			}
			m.ErrorCategories[code]++
		}
		idx := int(s.ScheduledAt.Sub(from) / window.Bucket)
		if idx < 0 {
			idx = 0
		}
		if idx >= bucketCount {
			idx = bucketCount - 1
		}
		b := &buckets[idx]
		b.completed++
		if s.Success {
			b.success++
			b.latencies = append(b.latencies, s.LatencyMs)
		} else {
			b.failed++
		}
	}

	m.NoData = m.Completed == 0
	if m.Completed > 0 {
		v := float64(m.Successful) / float64(m.Completed)
		m.Availability = &v
	}
	if len(latencies) > 0 {
		sort.Ints(latencies)
		mean := 0.0
		for _, l := range latencies {
			mean += float64(l)
		}
		mean /= float64(len(latencies))
		m.LatencyMeanMs = &mean
		p50 := Percentile(latencies, 50)
		p95 := Percentile(latencies, 95)
		m.LatencyP50Ms = &p50
		m.LatencyP95Ms = &p95
	}

	for _, b := range buckets {
		out := Bucket{
			Start:     b.start,
			Completed: b.completed,
			Success:   b.success,
			Failed:    b.failed,
		}
		if b.completed > 0 {
			v := float64(b.success) / float64(b.completed)
			out.Availability = &v
		}
		if len(b.latencies) > 0 {
			sort.Ints(b.latencies)
			mean := 0.0
			for _, l := range b.latencies {
				mean += float64(l)
			}
			mean /= float64(len(b.latencies))
			out.AvgLatencyMs = &mean
			p95 := Percentile(b.latencies, 95)
			out.P95LatencyMs = &p95
		}
		m.Buckets = append(m.Buckets, out)
	}
	return m
}

// Percentile returns the nearest-rank percentile of an already sorted slice.
func Percentile(sorted []int, p float64) int {
	if len(sorted) == 0 {
		return 0
	}
	if p <= 0 {
		return sorted[0]
	}
	if p >= 100 {
		return sorted[len(sorted)-1]
	}
	rank := int(math.Ceil(p / 100 * float64(len(sorted))))
	if rank < 1 {
		rank = 1
	}
	if rank > len(sorted) {
		rank = len(sorted)
	}
	return sorted[rank-1]
}

// Merge combines per-monitor metrics into a global aggregate without averaging percentiles:
// callers must supply raw samples to Aggregate directly for a true global percentile.
func SetCoverage(m *Metrics, expected int) {
	m.ExpectedChecks = expected
	if expected > 0 {
		cov := float64(m.Completed) / float64(expected)
		if cov > 1 {
			cov = 1
		}
		m.Coverage = &cov
		missed := expected - m.Completed
		if missed < 0 {
			missed = 0
		}
		m.MissedChecks = missed
	} else if m.Completed > 0 {
		one := 1.0
		m.Coverage = &one
	}
}

type bucketAccum struct {
	start     time.Time
	completed int
	success   int
	failed    int
	latencies []int
}
