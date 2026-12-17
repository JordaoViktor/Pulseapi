package incidents

import (
	"time"

	"github.com/JordaoViktor/pulseapi/backend/internal/domain"
)

type Outcome struct {
	State           string
	FailureStreak   int
	SuccessStreak   int
	OpenIncident    bool
	ResolveIncident bool
	ResolveReason   string
	IncidentReason  string
}

// ApplyScheduledFailure updates streaks and incident decisions for a failed scheduled check.
// An open incident keeps the monitor down until recovery_threshold consecutive successes.
func ApplyScheduledFailure(m domain.Monitor, failureThreshold int) Outcome {
	if failureThreshold < 1 {
		failureThreshold = 1
	}
	out := Outcome{
		FailureStreak: m.FailureStreak + 1,
		SuccessStreak: 0,
	}
	open := m.State == domain.StateDown
	if !open && out.FailureStreak >= failureThreshold {
		out.State = domain.StateDown
		out.OpenIncident = true
		out.IncidentReason = "threshold_reached"
		return out
	}
	if open {
		out.State = domain.StateDown
		return out
	}
	out.State = domain.StateDegraded
	return out
}

func ApplyScheduledSuccess(m domain.Monitor, recoveryThreshold int) Outcome {
	if recoveryThreshold < 1 {
		recoveryThreshold = 1
	}
	out := Outcome{
		FailureStreak: 0,
		SuccessStreak: m.SuccessStreak + 1,
	}
	if m.State == domain.StateDown {
		out.State = domain.StateDown
		if out.SuccessStreak >= recoveryThreshold {
			out.State = domain.StateOperational
			out.ResolveIncident = true
			out.ResolveReason = "recovered"
			out.SuccessStreak = 0
		}
		return out
	}
	out.State = domain.StateOperational
	return out
}

func OpenIncidentRecord(monitorID string, now time.Time, reason string) domain.Incident {
	return domain.Incident{
		MonitorID:     monitorID,
		OpenedAt:      now,
		OpeningReason: reason,
		LastFailureAt: now,
	}
}
