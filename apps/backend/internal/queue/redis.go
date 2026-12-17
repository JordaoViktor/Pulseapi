package queue

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	StreamName = "pulseapi:check_jobs"
	GroupName  = "workers"
	DeadLetter = "pulseapi:check_jobs:dlq"
)

type RedisQueue struct {
	client *redis.Client
}

func New(redisURL string) (*RedisQueue, error) {
	opts, err := redis.ParseURL(redisURL)
	if err != nil {
		return nil, fmt.Errorf("parse REDIS_URL: %w", err)
	}
	return &RedisQueue{client: redis.NewClient(opts)}, nil
}

func (q *RedisQueue) Client() *redis.Client { return q.client }

func (q *RedisQueue) Close() error { return q.client.Close() }

func (q *RedisQueue) Ping(ctx context.Context) error {
	return q.client.Ping(ctx).Err()
}

func (q *RedisQueue) EnsureGroup(ctx context.Context) error {
	err := q.client.XGroupCreateMkStream(ctx, StreamName, GroupName, "0").Err()
	if err != nil && !isBusyGroup(err) {
		return err
	}
	return nil
}

func isBusyGroup(err error) bool {
	return err != nil && len(err.Error()) >= 9 && err.Error()[:9] == "BUSYGROUP"
}

func (q *RedisQueue) PublishJob(ctx context.Context, jobID string) error {
	_, err := q.client.XAdd(ctx, &redis.XAddArgs{
		Stream: StreamName,
		Values: map[string]any{"job_id": jobID, "published_at": time.Now().UTC().Format(time.RFC3339Nano)},
	}).Result()
	if err != nil {
		return err
	}
	// The stream is an accelerator; PostgreSQL holds durable jobs and reconciliation re-dispatches
	// anything missing, so approximate trimming cannot lose durable work.
	_ = q.client.XTrimMaxLenApprox(ctx, StreamName, 10000, 0).Err()
	return nil
}

func (q *RedisQueue) PublishDeadLetter(ctx context.Context, raw any, reason string) error {
	_, err := q.client.XAdd(ctx, &redis.XAddArgs{
		Stream: DeadLetter,
		Values: map[string]any{"payload": fmt.Sprint(raw), "reason": reason, "at": time.Now().UTC().Format(time.RFC3339Nano)},
	}).Result()
	return err
}

type Message struct {
	ID     string
	JobID  string
	Fields map[string]any
}

func (q *RedisQueue) ReadGroup(ctx context.Context, consumer string, count int64, block time.Duration) ([]Message, error) {
	res, err := q.client.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: GroupName, Consumer: consumer, Streams: []string{StreamName, ">"}, Count: count, Block: block,
	}).Result()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Message
	for _, s := range res {
		for _, m := range s.Messages {
			jobID, _ := m.Values["job_id"].(string)
			out = append(out, Message{ID: m.ID, JobID: jobID, Fields: m.Values})
		}
	}
	return out, nil
}

func (q *RedisQueue) Ack(ctx context.Context, ids ...string) error {
	if len(ids) == 0 {
		return nil
	}
	return q.client.XAck(ctx, StreamName, GroupName, ids...).Err()
}

// AutoClaim reclaims abandoned pending entries older than minIdle.
func (q *RedisQueue) AutoClaim(ctx context.Context, consumer string, minIdle time.Duration, start string, count int64) ([]Message, error) {
	if start == "" {
		start = "0-0"
	}
	msgs, _, err := q.client.XAutoClaim(ctx, &redis.XAutoClaimArgs{
		Stream: StreamName, Group: GroupName, Consumer: consumer, MinIdle: minIdle, Start: start, Count: count,
	}).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]Message, 0, len(msgs))
	for _, m := range msgs {
		jobID, _ := m.Values["job_id"].(string)
		out = append(out, Message{ID: m.ID, JobID: jobID, Fields: m.Values})
	}
	return out, nil
}
