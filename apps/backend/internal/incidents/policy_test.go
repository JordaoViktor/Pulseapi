package incidents

import (
	"testing"

	"github.com/JordaoViktor/pulseapi/backend/internal/domain"
)

func TestFailureThresholdAndDegraded(t *testing.T) {
	m := domain.Monitor{State: domain.StateOperational, FailureThreshold: 3}
	o := ApplyScheduledFailure(m, 3)
	if o.State != domain.StateDegraded || o.FailureStreak != 1 || o.OpenIncident {
		t.Fatalf("first failure should degrade only: %+v", o)
	}
	m.State = o.State
	m.FailureStreak = o.FailureStreak
	o = ApplyScheduledFailure(m, 3)
	if o.State != domain.StateDegraded || o.FailureStreak != 2 || o.OpenIncident {
		t.Fatalf("second failure should remain degraded: %+v", o)
	}
	m.State = o.State
	m.FailureStreak = o.FailureStreak
	o = ApplyScheduledFailure(m, 3)
	if o.State != domain.StateDown || o.FailureStreak != 3 || !o.OpenIncident || o.IncidentReason == "" {
		t.Fatalf("third failure should open incident: %+v", o)
	}
}

func TestOpenIncidentRequiresRecoveryThreshold(t *testing.T) {
	m := domain.Monitor{State: domain.StateDown, FailureStreak: 3, SuccessStreak: 0}
	o := ApplyScheduledSuccess(m, 2)
	if o.State != domain.StateDown || o.ResolveIncident || o.SuccessStreak != 1 {
		t.Fatalf("one success must not resolve: %+v", o)
	}
	// Another failure while down resets success streak and stays down, no new incident.
	o = ApplyScheduledFailure(domain.Monitor{State: o.State, SuccessStreak: o.SuccessStreak, FailureStreak: 3}, 3)
	if o.State != domain.StateDown || o.OpenIncident {
		t.Fatalf("failure while down must not open duplicate incident: %+v", o)
	}
	m.SuccessStreak = 1
	o = ApplyScheduledSuccess(m, 2)
	if o.State != domain.StateOperational || !o.ResolveIncident || o.ResolveReason != "recovered" {
		t.Fatalf("recovery threshold should resolve incident: %+v", o)
	}
}

func TestSuccessfulProbeResetsFailureStreak(t *testing.T) {
	m := domain.Monitor{State: domain.StateDegraded, FailureStreak: 2}
	o := ApplyScheduledSuccess(m, 2)
	if o.State != domain.StateOperational || o.FailureStreak != 0 {
		t.Fatalf("success should reset streak: %+v", o)
	}
}
