package worker

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"github.com/JordaoViktor/pulseapi/backend/internal/cache"
	"github.com/JordaoViktor/pulseapi/backend/internal/config"
	"github.com/JordaoViktor/pulseapi/backend/internal/notifications"
	"github.com/JordaoViktor/pulseapi/backend/internal/observability"
	"github.com/JordaoViktor/pulseapi/backend/internal/probe"
	"github.com/JordaoViktor/pulseapi/backend/internal/queue"
	"github.com/JordaoViktor/pulseapi/backend/internal/realtime"
	"github.com/JordaoViktor/pulseapi/backend/internal/store/postgres"
	"github.com/google/uuid"
)

type Worker struct {
	Cfg     *config.Config
	Store   *postgres.Store
	Metrics *observability.Metrics
	Bus     realtime.Bus
	Cache   *cache.Cache
	Queue   *queue.RedisQueue
	Prober  *probe.Prober
	Sender  notifications.Sender
	Logger  *slog.Logger
	ID      string

	activeMu sync.Mutex
	active   int
}

func (w *Worker) setActive(delta int) {
	w.activeMu.Lock()
	w.active += delta
	n := w.active
	w.activeMu.Unlock()
	w.Metrics.WorkersActive.Set(float64(n))
}

func (w *Worker) Run(ctx context.Context) error {
	w.ID = "worker-" + uuid.NewString()[:8]
	if w.Queue != nil {
		_ = w.Queue.EnsureGroup(ctx)
	}
	var wg sync.WaitGroup
	start := func(fn func(context.Context)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn(ctx)
		}()
	}

	start(w.schedulerLoop)
	start(w.recoveryLoop)
	start(w.outboxLoop)
	start(w.deliveryLoop)
	start(w.cleanupLoop)
	if w.Queue != nil {
		start(w.reconcileLoop)
		for i := 0; i < w.Cfg.WorkerConcurrency; i++ {
			start(w.redisConsumerLoop)
		}
	} else {
		for i := 0; i < w.Cfg.WorkerConcurrency; i++ {
			start(w.postgresWorkerLoop)
		}
	}
	wg.Wait()
	return ctx.Err()
}

func (w *Worker) schedulerLoop(ctx context.Context) {
	ticker := time.NewTicker(w.Cfg.SchedulerTick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.schedulerTick(ctx)
		}
	}
}

func (w *Worker) schedulerTick(ctx context.Context) {
	ctx, span := observability.Span(ctx, "scheduler.claim_due")
	defer span.End()
	now := time.Now().UTC()
	claimed, err := w.Store.ClaimDueMonitors(ctx, now, 100)
	if err != nil {
		if ctx.Err() == nil {
			w.Logger.Error("scheduler claim failed", "error", err)
		}
		return
	}
	if w.Queue != nil {
		for _, job := range claimed {
			if err := w.Queue.PublishJob(ctx, job.JobID); err != nil {
				w.Metrics.QueueDegraded.Set(1)
				w.Logger.Warn("redis publish failed; job remains durable in PostgreSQL", "job_id", job.JobID, "error", err)
				continue
			}
			if err := w.Store.MarkJobDispatched(ctx, job.JobID, now); err != nil {
				w.Logger.Warn("mark job dispatched failed", "job_id", job.JobID, "error", err)
			}
		}
	}
	for _, job := range claimed {
		w.Metrics.SchedulerLag.Observe(job.Lag.Seconds())
	}
	if n, err := w.Store.CountQueuedJobs(ctx); err == nil {
		w.Metrics.JobsQueued.Set(float64(n))
	}
}

func (w *Worker) recoveryLoop(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if n, err := w.Store.RecoverExpiredLeases(ctx, time.Now().UTC()); err != nil {
				if ctx.Err() == nil {
					w.Logger.Error("lease recovery failed", "error", err)
				}
			} else if n > 0 {
				w.Logger.Warn("recovered expired job leases", "count", n)
			}
			if n, err := w.Store.CountQueuedJobs(ctx); err == nil {
				w.Metrics.JobsQueued.Set(float64(n))
			}
		}
	}
}

func (w *Worker) postgresWorkerLoop(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		now := time.Now().UTC()
		leaseToken := uuid.NewString()
		job, err := w.Store.ClaimJob(ctx, w.ID, leaseToken, 2*time.Minute, now)
		if err != nil {
			if ctx.Err() == nil {
				w.Logger.Error("claim job failed", "error", err)
			}
			if !sleepCtx(ctx, time.Second) {
				return
			}
			continue
		}
		if job == nil {
			if !sleepCtx(ctx, 300*time.Millisecond) {
				return
			}
			continue
		}
		if err := w.processJob(ctx, *job); err != nil && ctx.Err() == nil {
			w.Logger.Error("process job failed", "job_id", job.Job.ID, "error", err)
		}
	}
}

func (w *Worker) reconcileLoop(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := time.Now().UTC()
			ids, err := w.Store.ListJobsToDispatch(ctx, now, now.Add(-15*time.Second), 100)
			if err != nil {
				w.Metrics.DependencyErrors.WithLabelValues("postgres").Inc()
				w.Logger.Error("reconcile dispatch query failed", "error", err)
				continue
			}
			degraded := false
			for _, id := range ids {
				if err := w.Queue.PublishJob(ctx, id); err != nil {
					degraded = true
					w.Metrics.DependencyErrors.WithLabelValues("redis").Inc()
					break
				}
				if err := w.Store.MarkJobDispatched(ctx, id, now); err != nil {
					degraded = true
					_ = err
				}
			}
			if degraded {
				w.Metrics.QueueDegraded.Set(1)
			} else {
				w.Metrics.QueueDegraded.Set(0)
			}
		}
	}
}

func (w *Worker) redisConsumerLoop(ctx context.Context) {
	consumer := w.ID + "-" + uuid.NewString()[:8]
	claimTicker := time.NewTicker(30 * time.Second)
	defer claimTicker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-claimTicker.C:
			msgs, err := w.Queue.AutoClaim(ctx, consumer, 60*time.Second, "0-0", 20)
			if err != nil {
				w.Metrics.DependencyErrors.WithLabelValues("redis").Inc()
				w.Logger.Warn("xautoclaim failed", "error", err)
			} else {
				w.handleRedisMessages(ctx, msgs)
			}
		default:
		}
		msgs, err := w.Queue.ReadGroup(ctx, consumer, 1, 2*time.Second)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			w.Metrics.DependencyErrors.WithLabelValues("redis").Inc()
			w.Metrics.QueueDegraded.Set(1)
			if !sleepCtx(ctx, time.Second) {
				return
			}
			continue
		}
		w.Metrics.QueueDegraded.Set(0)
		if len(msgs) > 0 {
			w.handleRedisMessages(ctx, msgs)
		}
	}
}

func (w *Worker) handleRedisMessages(ctx context.Context, msgs []queue.Message) {
	for _, msg := range msgs {
		if msg.JobID == "" || !validUUID(msg.JobID) {
			w.Metrics.JobRetries.Inc()
			_ = w.Queue.PublishDeadLetter(ctx, msg.Fields, "malformed job message")
			_ = w.Queue.Ack(ctx, msg.ID)
			w.Logger.Warn("dead-lettered malformed queue message", "message_id", msg.ID)
			continue
		}
		now := time.Now().UTC()
		job, err := w.Store.ClaimJobByID(ctx, msg.JobID, w.ID, uuid.NewString(), 2*time.Minute, now)
		if err != nil {
			w.Metrics.DependencyErrors.WithLabelValues("postgres").Inc()
			w.Logger.Error("claim job by id failed; leaving message pending", "job_id", msg.JobID, "error", err)
			if !sleepCtx(ctx, time.Second) {
				return
			}
			continue
		}
		if job == nil {
			// Duplicate/replayed delivery or job already handled, running elsewhere or not yet due.
			_ = w.Queue.Ack(ctx, msg.ID)
			continue
		}
		if err := w.processJob(ctx, *job); err != nil {
			w.Logger.Error("process job failed; leaving message pending for reclaim", "job_id", msg.JobID, "error", err)
			continue
		}
		_ = w.Queue.Ack(ctx, msg.ID)
	}
}

func (w *Worker) processJob(ctx context.Context, job postgres.JobToRun) error {
	ctx = observability.ExtractTraceParent(ctx, derefString(job.Job.TraceParent))
	ctx, span := observability.Span(ctx, "probe.execute")
	defer span.End()
	w.setActive(1)
	defer w.setActive(-1)

	cfg := probe.Config{
		URL: job.Monitor.URL, Method: job.Monitor.Method,
		Timeout:           time.Duration(job.Monitor.TimeoutMs) * time.Millisecond,
		ExpectedStatusMin: job.Monitor.ExpectedStatusMin,
		ExpectedStatusMax: job.Monitor.ExpectedStatusMax,
		FollowRedirects:   job.Monitor.FollowRedirects,
	}
	res := w.Prober.Probe(ctx, cfg)
	w.Metrics.CheckDuration.Observe(float64(res.LatencyMs) / 1000)
	if res.Success {
		w.Metrics.ChecksTotal.WithLabelValues("success", "none").Inc()
	} else {
		cat := res.ErrorCode
		if cat == "" {
			cat = probe.ErrorInternal
		}
		w.Metrics.ChecksTotal.WithLabelValues("failure", cat).Inc()
	}

	if res.ErrorCode == probe.ErrorInternal {
		retryAt := time.Now().UTC().Add(withJitter(notifications.Backoff(job.Job.Attempts)))
		w.Metrics.JobRetries.Inc()
		_, err := w.Store.FailJobRetry(ctx, job.Job.ID, job.Job.LeaseToken, "internal probe processing error", time.Now().UTC(), retryAt)
		return err
	}

	var errCode *string
	if res.ErrorCode != "" {
		code := res.ErrorCode
		errCode = &code
	}
	comp, err := w.Store.CompleteJob(ctx, postgres.CompleteInput{
		JobID: job.Job.ID, LeaseToken: job.Job.LeaseToken,
		StartedAt: res.StartedAt, FinishedAt: res.FinishedAt, LatencyMs: res.LatencyMs,
		HTTPStatus: res.HTTPStatus, Success: res.Success, ErrorCode: errCode, TLSNotAfter: res.TLSNotAfter,
		DNSms: res.DNSms, ConnectMs: res.ConnectMs, TLSMs: res.TLSMs, TTFBMs: res.TTFBMs,
	})
	if err != nil {
		retryAt := time.Now().UTC().Add(withJitter(notifications.Backoff(job.Job.Attempts)))
		_, _ = w.Store.FailJobRetry(ctx, job.Job.ID, job.Job.LeaseToken, "result persistence failed", time.Now().UTC(), retryAt)
		return err
	}
	w.invalidateCache(ctx, job.Monitor.ID)
	if comp.Stale || comp.Duplicate {
		return nil
	}

	var httpStatus any
	if res.HTTPStatus != nil {
		httpStatus = *res.HTTPStatus
	}
	var errorCode any
	if res.ErrorCode != "" {
		errorCode = res.ErrorCode
	}
	w.publish(ctx, realtime.NewEvent("monitor.check.completed", comp.MonitorID, map[string]any{
		"state": comp.MonitorState, "latency_ms": res.LatencyMs, "http_status": httpStatus,
		"success": res.Success, "source": comp.Source, "error_code": errorCode,
		"finished_at": res.FinishedAt.UTC(),
	}))
	if comp.IncidentOpened != nil {
		w.Metrics.IncidentTransitions.WithLabelValues("opened").Inc()
		w.publish(ctx, realtime.NewEvent("incident.opened", comp.MonitorID, map[string]any{
			"incident_id": comp.IncidentOpened.ID, "reason": comp.IncidentOpened.OpeningReason,
			"opened_at": comp.IncidentOpened.OpenedAt.UTC(),
		}))
	}
	if comp.IncidentResolved != nil {
		w.Metrics.IncidentTransitions.WithLabelValues("resolved").Inc()
		result := "resolved"
		if comp.IncidentResolved.ResolutionReason != nil {
			result = *comp.IncidentResolved.ResolutionReason
		}
		w.publish(ctx, realtime.NewEvent("incident.resolved", comp.MonitorID, map[string]any{
			"incident_id": comp.IncidentResolved.ID, "resolution_reason": result,
			"resolved_at": comp.IncidentResolved.ResolvedAt,
		}))
	}
	return nil
}

func (w *Worker) invalidateCache(ctx context.Context, monitorID string) {
	if w.Cache == nil {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	w.Cache.DeletePattern(cctx, "pulseapi:cache:metrics:"+monitorID+":*")
	w.Cache.DeletePattern(cctx, "pulseapi:cache:overview:*")
}

func (w *Worker) publish(ctx context.Context, ev realtime.Event) {
	if w.Bus == nil {
		return
	}
	pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := w.Bus.Publish(pctx, ev); err != nil {
		w.Metrics.DependencyErrors.WithLabelValues("realtime").Inc()
		w.Logger.Warn("realtime publish failed", "type", ev.Type, "error", err)
	}
}

func (w *Worker) outboxLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.outboxTick(ctx)
		}
	}
}

func (w *Worker) outboxTick(ctx context.Context) {
	now := time.Now().UTC()
	leaseToken := uuid.NewString()
	events, err := w.Store.ClaimOutboxEvents(ctx, w.ID, leaseToken, 30*time.Second, now, 20)
	if err != nil {
		if ctx.Err() == nil {
			w.Logger.Error("claim outbox events failed", "error", err)
		}
		return
	}
	for _, ev := range events {
		targets, err := w.Store.EventChannelTargets(ctx, ev)
		if err != nil {
			_ = w.Store.FailOutboxEvent(ctx, ev.ID, ev.LeaseToken, "target resolution failed", now.Add(notifications.Backoff(ev.Attempts+1)), now)
			continue
		}
		incidentID := deliveryIncidentID(ev)
		for _, channelID := range targets {
			dedupe := ev.DedupeKey + ":" + channelID
			if _, _, err := w.Store.InsertDelivery(ctx, ev.ID, incidentID, channelID, ev.Type, dedupe, now); err != nil {
				w.Logger.Error("insert delivery failed", "outbox_event_id", ev.ID, "error", err)
			}
		}
		if err := w.Store.CompleteOutboxEvent(ctx, ev.ID, ev.LeaseToken, now); err != nil {
			w.Logger.Warn("complete outbox event failed", "outbox_event_id", ev.ID, "error", err)
		}
	}
}

func deliveryIncidentID(ev postgres.OutboxEvent) *string {
	if ev.Type != notifications.EventIncidentOpened && ev.Type != notifications.EventIncidentResolved {
		return nil
	}
	var p notifications.IncidentPayload
	if json.Unmarshal(ev.Payload, &p) != nil || p.IncidentID == "" {
		return nil
	}
	id := p.IncidentID
	return &id
}

func (w *Worker) deliveryLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.deliveryTick(ctx)
		}
	}
}

func (w *Worker) deliveryTick(ctx context.Context) {
	now := time.Now().UTC()
	works, err := w.Store.ClaimDueDeliveries(ctx, now, 60*time.Second, 10)
	if err != nil {
		if ctx.Err() == nil {
			w.Logger.Error("claim deliveries failed", "error", err)
		}
		return
	}
	for _, work := range works {
		w.processDelivery(ctx, work, now)
	}
}

func (w *Worker) processDelivery(ctx context.Context, work postgres.DeliveryWork, now time.Time) {
	ctx, span := observability.Span(ctx, "notification.deliver")
	defer span.End()

	lastError := func(msg string) *string { return &msg }
	mark := func(status string, msg *string, next *time.Time, sent *time.Time, outcome string) {
		w.Metrics.NotificationAttempts.WithLabelValues(work.Channel.Type, outcome).Inc()
		_ = w.Store.MarkDeliveryResult(context.WithoutCancel(ctx), work.ID, status, msg, next, sent, time.Now().UTC())
		monitorID := ""
		if work.IncidentID != nil {
			monitorID = ""
		}
		w.publish(context.WithoutCancel(ctx), realtime.NewEvent("notification.updated", monitorID, map[string]any{
			"delivery_id": work.ID, "channel_id": work.Channel.ID, "incident_id": work.IncidentID,
			"event_type": work.EventType, "status": status,
		}))
	}

	if !work.Channel.Enabled {
		mark("failed", lastError("channel disabled"), nil, nil, "permanent")
		return
	}
	plain, err := notifications.DecryptConfig(w.Cfg.EncryptionKey, work.Channel.Cipher, work.Channel.Nonce)
	if err != nil {
		mark("failed", lastError("channel configuration could not be decrypted"), nil, nil, "permanent")
		return
	}
	var chCfg notifications.ChannelConfig
	if err := json.Unmarshal(plain, &chCfg); err != nil {
		mark("failed", lastError("invalid channel configuration"), nil, nil, "permanent")
		return
	}
	msg, err := notifications.BuildMessage(work.EventType, work.EventPayload)
	if err != nil {
		mark("dead", lastError("unsupported notification event"), nil, nil, "permanent")
		return
	}
	sendCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	err = w.Sender.Send(sendCtx, work.Channel.Type, chCfg, msg)
	cancel()
	if err == nil {
		t := time.Now().UTC()
		mark("sent", nil, nil, &t, "success")
		return
	}
	var de *notifications.DeliveryError
	permanent := errors.As(err, &de) && de.Permanent
	retryAfter := time.Duration(0)
	if errors.As(err, &de) && de.RetryAfter > 0 {
		retryAfter = time.Duration(de.RetryAfter) * time.Second
	}
	msgText := safeDeliveryError(err)
	if permanent {
		mark("failed", lastError(msgText), nil, nil, "permanent")
		return
	}
	if work.Attempts >= 5 {
		mark("dead", lastError(msgText), nil, nil, "dead")
		return
	}
	delay := withJitter(notifications.Backoff(work.Attempts))
	if retryAfter > delay {
		delay = retryAfter
	}
	next := time.Now().UTC().Add(delay)
	mark("pending", lastError(msgText), &next, nil, "retry")
}

func safeDeliveryError(err error) string {
	msg := err.Error()
	if len(msg) > 300 {
		msg = msg[:300]
	}
	// Defensive redaction in case an adapter error ever includes a webhook URL.
	for _, prefix := range []string{"https://", "http://"} {
		for {
			i := strings.Index(msg, prefix)
			if i < 0 {
				break
			}
			end := i + len(prefix)
			for end < len(msg) && msg[end] != ' ' && msg[end] != '"' && msg[end] != '\'' {
				end++
			}
			msg = msg[:i] + "[redacted-url]" + msg[end:]
		}
	}
	return msg
}

func (w *Worker) cleanupLoop(ctx context.Context) {
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			w.cleanup(ctx)
		case <-ticker.C:
			w.cleanup(ctx)
		}
	}
}

func (w *Worker) cleanup(ctx context.Context) {
	now := time.Now().UTC()
	results, incidents, jobs, err := w.Store.CleanupRetention(ctx, now, w.Cfg.CheckRetentionDays, w.Cfg.IncidentRetentionDays)
	if err != nil {
		if ctx.Err() == nil {
			w.Logger.Error("retention cleanup failed", "error", err)
		}
		return
	}
	sessions, err := w.Store.CleanupSessions(ctx, now)
	if err != nil {
		w.Logger.Warn("session cleanup failed", "error", err)
	}
	if results+incidents+jobs+sessions > 0 {
		w.Logger.Info("retention cleanup completed", "check_results", results, "incidents", incidents, "jobs", jobs, "sessions", sessions)
	}
}

func withJitter(d time.Duration) time.Duration {
	if d <= 0 {
		return time.Second
	}
	j := time.Duration(rand.Int64N(int64(d / 5)))
	return d + j
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func validUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	_, err := uuid.Parse(s)
	return err == nil
}
