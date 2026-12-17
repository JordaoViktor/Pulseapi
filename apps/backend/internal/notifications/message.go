package notifications

import (
	"encoding/json"
	"fmt"
	"time"
)

const (
	EventIncidentOpened   = "incident.opened"
	EventIncidentResolved = "incident.resolved"
	EventTLSExpiring      = "tls.expiring"
	EventChannelTest      = "channel.test"
)

type IncidentPayload struct {
	IncidentID      string     `json:"incident_id"`
	MonitorID       string     `json:"monitor_id"`
	MonitorName     string     `json:"monitor_name"`
	Reason          string     `json:"reason"`
	OpenedAt        time.Time  `json:"opened_at"`
	ResolvedAt      *time.Time `json:"resolved_at,omitempty"`
	DurationSeconds *int       `json:"duration_seconds,omitempty"`
}

type TLSPayload struct {
	MonitorID   string    `json:"monitor_id"`
	MonitorName string    `json:"monitor_name"`
	TLSNotAfter time.Time `json:"tls_not_after"`
	DaysLeft    int       `json:"days_left"`
}

type TestPayload struct {
	ChannelID   string `json:"channel_id"`
	ChannelName string `json:"channel_name"`
}

func BuildMessage(eventType string, raw json.RawMessage) (Message, error) {
	switch eventType {
	case EventIncidentOpened:
		var p IncidentPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return Message{}, err
		}
		subject := fmt.Sprintf("[DOWN] %s", p.MonitorName)
		body := fmt.Sprintf("PulseAPI incident opened\n\nMonitor: %s\nCategory: %s\nOpened at (UTC): %s\n\nThis alert is sent once per incident transition. Further failed checks do not create additional opening alerts.",
			p.MonitorName, p.Reason, p.OpenedAt.UTC().Format(time.RFC3339))
		return Message{Subject: subject, Body: body}, nil
	case EventIncidentResolved:
		var p IncidentPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return Message{}, err
		}
		subject := fmt.Sprintf("[RESOLVED] %s", p.MonitorName)
		body := fmt.Sprintf("PulseAPI incident resolved\n\nMonitor: %s\nResolution: %s\nOpened at (UTC): %s\nResolved at (UTC): %s\n",
			p.MonitorName, p.Reason, p.OpenedAt.UTC().Format(time.RFC3339), formatTime(p.ResolvedAt))
		return Message{Subject: subject, Body: body}, nil
	case EventTLSExpiring:
		var p TLSPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return Message{}, err
		}
		subject := fmt.Sprintf("[TLS] %s certificate expires in %d days", p.MonitorName, p.DaysLeft)
		body := fmt.Sprintf("PulseAPI TLS certificate warning\n\nMonitor: %s\nCertificate not after (UTC): %s\nDays remaining: %d\n\nThis reminder is sent once per certificate and threshold and resets when the certificate changes.",
			p.MonitorName, p.TLSNotAfter.UTC().Format(time.RFC3339), p.DaysLeft)
		return Message{Subject: subject, Body: body}, nil
	case EventChannelTest:
		var p TestPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return Message{}, err
		}
		name := p.ChannelName
		if name == "" {
			name = "notification channel"
		}
		return Message{
			Subject: "PulseAPI test notification",
			Body:    fmt.Sprintf("This is a test notification for channel %q. Your PulseAPI notification channel is configured and reachable.", name),
		}, nil
	default:
		return Message{}, fmt.Errorf("unknown outbox event type %q", eventType)
	}
}

func formatTime(t *time.Time) string {
	if t == nil {
		return "n/a"
	}
	return t.UTC().Format(time.RFC3339)
}

// Backoff returns bounded exponential backoff for delivery attempt N (1-based).
func Backoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if attempt > 6 {
		attempt = 6
	}
	d := time.Duration(1<<uint(attempt-1)) * 10 * time.Second
	if d > 5*time.Minute {
		d = 5 * time.Minute
	}
	return d
}
