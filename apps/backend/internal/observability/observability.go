package observability

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"go.opentelemetry.io/otel/trace"
)

type Metrics struct {
	ChecksTotal          *prometheus.CounterVec
	CheckDuration        prometheus.Histogram
	JobsQueued           prometheus.Gauge
	WorkersActive        prometheus.Gauge
	SchedulerLag         prometheus.Histogram
	JobRetries           prometheus.Counter
	NotificationAttempts *prometheus.CounterVec
	IncidentTransitions  *prometheus.CounterVec
	HTTPRequests         *prometheus.CounterVec
	HTTPDuration         *prometheus.HistogramVec
	WSConnections        prometheus.Gauge
	DependencyErrors     *prometheus.CounterVec
	QueueDegraded        prometheus.Gauge
}

func NewMetrics(reg prometheus.Registerer) *Metrics {
	if reg == nil {
		reg = prometheus.DefaultRegisterer
	}
	f := promauto.With(reg)
	return &Metrics{
		ChecksTotal: f.NewCounterVec(prometheus.CounterOpts{
			Name: "pulseapi_checks_total",
			Help: "Completed probes by bounded outcome and error category.",
		}, []string{"outcome", "error_category"}),
		CheckDuration: f.NewHistogram(prometheus.HistogramOpts{
			Name:    "pulseapi_check_duration_seconds",
			Help:    "Probe elapsed duration in seconds (monotonic clock).",
			Buckets: []float64{0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30},
		}),
		JobsQueued: f.NewGauge(prometheus.GaugeOpts{
			Name: "pulseapi_jobs_queued",
			Help: "Durable check jobs currently queued or running.",
		}),
		WorkersActive: f.NewGauge(prometheus.GaugeOpts{
			Name: "pulseapi_workers_active",
			Help: "Probe workers currently executing a check.",
		}),
		SchedulerLag: f.NewHistogram(prometheus.HistogramOpts{
			Name:    "pulseapi_scheduler_lag_seconds",
			Help:    "Seconds between a monitor's due time and the scheduler tick that claimed it.",
			Buckets: []float64{0.01, 0.1, 0.5, 1, 2.5, 5, 10, 30, 60, 300},
		}),
		JobRetries: f.NewCounter(prometheus.CounterOpts{
			Name: "pulseapi_job_retries_total",
			Help: "Check job retries caused by internal/transient processing failures.",
		}),
		NotificationAttempts: f.NewCounterVec(prometheus.CounterOpts{
			Name: "pulseapi_notification_attempts_total",
			Help: "Notification delivery attempts by channel type and outcome.",
		}, []string{"channel", "outcome"}),
		IncidentTransitions: f.NewCounterVec(prometheus.CounterOpts{
			Name: "pulseapi_incident_transitions_total",
			Help: "Incident transitions by bounded transition type.",
		}, []string{"transition"}),
		HTTPRequests: f.NewCounterVec(prometheus.CounterOpts{
			Name: "pulseapi_http_requests_total",
			Help: "HTTP API requests by route template, method and status class.",
		}, []string{"route", "method", "status_class"}),
		HTTPDuration: f.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "pulseapi_http_request_duration_seconds",
			Help:    "HTTP API request duration in seconds.",
			Buckets: prometheus.DefBuckets,
		}, []string{"route", "method"}),
		WSConnections: f.NewGauge(prometheus.GaugeOpts{
			Name: "pulseapi_ws_connections",
			Help: "Active WebSocket connections on this API process.",
		}),
		DependencyErrors: f.NewCounterVec(prometheus.CounterOpts{
			Name: "pulseapi_dependency_errors_total",
			Help: "Database and Redis errors by component.",
		}, []string{"component"}),
		QueueDegraded: f.NewGauge(prometheus.GaugeOpts{
			Name: "pulseapi_queue_degraded",
			Help: "1 when Redis queue processing is degraded and reconciling from PostgreSQL.",
		}),
	}
}

// SetupTracing configures OTLP trace export. An empty endpoint keeps the no-op provider.
func SetupTracing(ctx context.Context, serviceName, endpoint string, ratio float64) (func(context.Context) error, error) {
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	if strings.TrimSpace(endpoint) == "" {
		return func(context.Context) error { return nil }, nil
	}
	hostport := endpoint
	if u, err := url.Parse(endpoint); err == nil && u.Host != "" {
		hostport = u.Host
	}
	opts := []otlptracegrpc.Option{
		otlptracegrpc.WithEndpoint(hostport),
		otlptracegrpc.WithTimeout(3 * time.Second),
	}
	if !strings.HasPrefix(strings.ToLower(endpoint), "https://") {
		opts = append(opts, otlptracegrpc.WithInsecure())
	}
	exporter, err := otlptracegrpc.New(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("create OTLP exporter: %w", err)
	}
	res, err := resource.New(ctx, resource.WithAttributes(semconv.ServiceName(serviceName)))
	if err != nil {
		res = resource.Default()
	}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(ratio))),
	)
	otel.SetTracerProvider(tp)
	return tp.Shutdown, nil
}

func InjectTraceParent(ctx context.Context) string {
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	if tp := carrier.Get("traceparent"); tp != "" {
		return tp
	}
	return ""
}

func ExtractTraceParent(ctx context.Context, traceParent string) context.Context {
	if traceParent == "" {
		return ctx
	}
	carrier := propagation.MapCarrier{"traceparent": traceParent}
	return otel.GetTextMapPropagator().Extract(ctx, carrier)
}

func Span(ctx context.Context, name string) (context.Context, trace.Span) {
	return otel.Tracer("pulseapi").Start(ctx, name)
}

func HTTPStatusClass(code int) string {
	return strconv.Itoa(code/100) + "xx"
}

func StatusClassFor(code int) string {
	if code < 100 || code > 599 {
		return "0xx"
	}
	return HTTPStatusClass(code)
}
