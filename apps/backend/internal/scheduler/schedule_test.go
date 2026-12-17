package scheduler

import (
	"testing"
	"time"
)

func TestNextCheckAfterClaim(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	interval := 60 * time.Second

	// On cadence: previous slot due now, next is one interval later.
	due := now
	if got := NextCheckAfterClaim(due, now, interval); !got.Equal(now.Add(interval)) {
		t.Fatalf("on cadence: got %v", got)
	}

	// Slightly early relative to next slot: keep cadence.
	prev := now.Add(-10 * time.Second)
	if got := NextCheckAfterClaim(prev, now, interval); !got.Equal(prev.Add(interval)) {
		t.Fatalf("cadence preserved: got %v", got)
	}

	// Long overdue: coalesce instead of creating a burst of catch-up checks.
	old := now.Add(-24 * time.Hour)
	if got := NextCheckAfterClaim(old, now, interval); !got.Equal(now.Add(interval)) {
		t.Fatalf("overdue coalesced: got %v", got)
	}
}

func TestIsDue(t *testing.T) {
	now := time.Now()
	if !IsDue(now.Add(-time.Second), now) {
		t.Fatal("past slot should be due")
	}
	if IsDue(now.Add(time.Second), now) {
		t.Fatal("future slot should not be due")
	}
}
