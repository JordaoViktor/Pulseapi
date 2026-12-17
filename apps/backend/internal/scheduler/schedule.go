package scheduler

import "time"

// NextCheckAfterClaim advances the monitor's next_check_at after a due slot is claimed.
// If the monitor was overdue by more than one interval (for example after downtime), overdue
// slots are coalesced: the next check is scheduled one interval from now instead of a burst
// of catch-up probes. Missed coverage is visible as gaps in expected vs completed checks.
func NextCheckAfterClaim(previous, now time.Time, interval time.Duration) time.Time {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	next := previous.Add(interval)
	if next.Before(now) || next.Equal(now) {
		next = now.Add(interval)
	}
	return next.UTC()
}

// IsDue reports whether a monitor should be claimed at the given time.
func IsDue(nextCheckAt, now time.Time) bool {
	return !nextCheckAt.After(now)
}
