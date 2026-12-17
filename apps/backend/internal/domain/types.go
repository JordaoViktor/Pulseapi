package domain

import "time"

const (
	StatePending     = "pending"
	StateOperational = "operational"
	StateDegraded    = "degraded"
	StateDown        = "down"
	StatePaused      = "paused"
)

const (
	SourceScheduled = "scheduled"
	SourceManual    = "manual"
)

type Monitor struct {
	ID                string     `json:"id"`
	Name              string     `json:"name"`
	URL               string     `json:"url"`
	Method            string     `json:"method"`
	IntervalSeconds   int        `json:"interval_seconds"`
	TimeoutMs         int        `json:"timeout_ms"`
	ExpectedStatusMin int        `json:"expected_status_min"`
	ExpectedStatusMax int        `json:"expected_status_max"`
	Enabled           bool       `json:"enabled"`
	NextCheckAt       time.Time  `json:"next_check_at"`
	ConfigVersion     int        `json:"config_version"`
	State             string     `json:"state"`
	FailureStreak     int        `json:"failure_streak"`
	SuccessStreak     int        `json:"success_streak"`
	FailureThreshold  int        `json:"failure_threshold"`
	RecoveryThreshold int        `json:"recovery_threshold"`
	TLSWarnDays       int        `json:"tls_warn_days"`
	TLSNotAfter       *time.Time `json:"tls_not_after,omitempty"`
	TLSWarnedFor      *time.Time `json:"-"`
	FollowRedirects   bool       `json:"follow_redirects"`
	LastCheckedAt     *time.Time `json:"last_checked_at,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
	ChannelIDs        []string   `json:"channel_ids,omitempty"`
}

type CheckJob struct {
	ID            string
	MonitorID     string
	ScheduledAt   time.Time
	Source        string
	ConfigVersion int
	State         string
	Attempts      int
	MaxAttempts   int
	LeaseOwner    string
	LeaseToken    string
	LeaseExpires  *time.Time
	NextAttemptAt time.Time
	DispatchedAt  *time.Time
	LastError     *string
	TraceParent   *string
	CreatedAt     time.Time
}

type CheckResult struct {
	ID          string     `json:"id"`
	JobID       string     `json:"job_id"`
	MonitorID   string     `json:"monitor_id"`
	Source      string     `json:"source"`
	ScheduledAt time.Time  `json:"scheduled_at"`
	StartedAt   time.Time  `json:"started_at"`
	FinishedAt  time.Time  `json:"finished_at"`
	LatencyMs   int        `json:"latency_ms"`
	HTTPStatus  *int       `json:"http_status"`
	Success     bool       `json:"success"`
	ErrorCode   *string    `json:"error_code"`
	TLSNotAfter *time.Time `json:"tls_not_after,omitempty"`
	DNSms       *int       `json:"dns_ms,omitempty"`
	ConnectMs   *int       `json:"connect_ms,omitempty"`
	TLSMs       *int       `json:"tls_ms,omitempty"`
	TTFBMs      *int       `json:"ttfb_ms,omitempty"`
}

type Incident struct {
	ID               string     `json:"id"`
	MonitorID        string     `json:"monitor_id"`
	MonitorName      string     `json:"monitor_name,omitempty"`
	OpenedAt         time.Time  `json:"opened_at"`
	ResolvedAt       *time.Time `json:"resolved_at"`
	OpeningReason    string     `json:"opening_reason"`
	ResolutionReason *string    `json:"resolution_reason"`
	LastFailureAt    time.Time  `json:"last_failure_at"`
}

type Delivery struct {
	ID          string     `json:"id"`
	IncidentID  *string    `json:"incident_id,omitempty"`
	ChannelID   string     `json:"channel_id"`
	ChannelName string     `json:"channel_name,omitempty"`
	ChannelType string     `json:"channel_type,omitempty"`
	EventType   string     `json:"event_type"`
	Status      string     `json:"status"`
	Attempts    int        `json:"attempts"`
	LastError   *string    `json:"last_error,omitempty"`
	SentAt      *time.Time `json:"sent_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

type Channel struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	Name      string    `json:"name"`
	Enabled   bool      `json:"enabled"`
	Summary   string    `json:"summary"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type PublicMonitorStatus struct {
	Label         string         `json:"label"`
	State         string         `json:"state"`
	Availability  *float64       `json:"availability"`
	LatencyP50Ms  *int           `json:"latency_p50_ms"`
	LastCheckedAt *time.Time     `json:"last_checked_at,omitempty"`
	UptimeBuckets []PublicBucket `json:"uptime_buckets"`
}

type PublicBucket struct {
	Start        time.Time `json:"start"`
	State        string    `json:"state"`
	Availability *float64  `json:"availability"`
}

type PublicIncident struct {
	MonitorLabel    string     `json:"monitor_label"`
	OpenedAt        time.Time  `json:"opened_at"`
	ResolvedAt      *time.Time `json:"resolved_at"`
	DurationSeconds *int       `json:"duration_seconds,omitempty"`
	CauseCategory   string     `json:"cause_category"`
	Summary         string     `json:"summary"`
}
