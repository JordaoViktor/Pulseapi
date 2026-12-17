package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

const PGChannel = "pulseapi_events"
const RedisChannel = "pulseapi:events"

type Event struct {
	Type       string         `json:"type"`
	EventID    string         `json:"event_id"`
	OccurredAt time.Time      `json:"occurred_at"`
	MonitorID  string         `json:"monitor_id,omitempty"`
	Data       map[string]any `json:"data,omitempty"`
}

func NewEvent(eventType, monitorID string, data map[string]any) Event {
	return Event{
		Type: eventType, EventID: uuid.NewString(), OccurredAt: time.Now().UTC(),
		MonitorID: monitorID, Data: data,
	}
}

type Bus interface {
	Publish(ctx context.Context, event Event) error
	Run(ctx context.Context, handler func(Event)) error
}

// MemoryBus is an in-process bus used in tests and as a fallback.
type MemoryBus struct {
	mu       sync.RWMutex
	handlers []func(Event)
}

func NewMemoryBus() *MemoryBus { return &MemoryBus{} }

func (b *MemoryBus) Publish(_ context.Context, ev Event) error {
	b.mu.RLock()
	hs := append([]func(Event){}, b.handlers...)
	b.mu.RUnlock()
	for _, h := range hs {
		h(ev)
	}
	return nil
}

func (b *MemoryBus) Run(ctx context.Context, handler func(Event)) error {
	b.mu.Lock()
	b.handlers = append(b.handlers, handler)
	b.mu.Unlock()
	<-ctx.Done()
	return ctx.Err()
}

type PostgresBus struct {
	Pool *pgxpool.Pool
}

func (b *PostgresBus) Publish(ctx context.Context, event Event) error {
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	if len(raw) > 7500 {
		return errors.New("realtime event exceeds NOTIFY payload limit")
	}
	_, err = b.Pool.Exec(ctx, `SELECT pg_notify($1, $2)`, PGChannel, string(raw))
	return err
}

func (b *PostgresBus) Run(ctx context.Context, handler func(Event)) error {
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		conn, err := b.Pool.Acquire(ctx)
		if err != nil {
			if !sleepCtx(ctx, 2*time.Second) {
				return ctx.Err()
			}
			continue
		}
		_, err = conn.Exec(ctx, `LISTEN `+PGChannel)
		if err != nil {
			conn.Release()
			if !sleepCtx(ctx, 2*time.Second) {
				return ctx.Err()
			}
			continue
		}
		for {
			notification, err := conn.Conn().WaitForNotification(ctx)
			if err != nil {
				conn.Release()
				break
			}
			var ev Event
			if json.Unmarshal([]byte(notification.Payload), &ev) == nil {
				handler(ev)
			}
		}
		if !sleepCtx(ctx, time.Second) {
			return ctx.Err()
		}
	}
}

type RedisBus struct {
	Client *redis.Client
}

func (b *RedisBus) Publish(ctx context.Context, event Event) error {
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	return b.Client.Publish(ctx, RedisChannel, raw).Err()
}

func (b *RedisBus) Run(ctx context.Context, handler func(Event)) error {
	pubsub := b.Client.Subscribe(ctx, RedisChannel)
	defer pubsub.Close()
	ch := pubsub.Channel()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case msg, ok := <-ch:
			if !ok {
				return errors.New("redis pubsub channel closed")
			}
			var ev Event
			if json.Unmarshal([]byte(msg.Payload), &ev) == nil {
				handler(ev)
			}
		}
	}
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

type Client struct {
	send   chan Event
	cancel context.CancelFunc
	hub    *Hub
	conn   *websocket.Conn
}

type Hub struct {
	mu      sync.Mutex
	clients map[*Client]struct{}
	logger  *slog.Logger
}

func NewHub(logger *slog.Logger) *Hub {
	return &Hub{clients: map[*Client]struct{}{}, logger: logger}
}

func (h *Hub) Count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

func (h *Hub) Broadcast(ev Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		select {
		case c.send <- ev:
		default:
			// Slow client: disconnect instead of blocking workers or the bus.
			delete(h.clients, c)
			close(c.send)
			c.cancel()
			if c.conn != nil {
				_ = c.conn.Close(websocket.StatusPolicyViolation, "slow client")
			}
		}
	}
}

// Serve registers the connection and blocks until the client disconnects or ctx is cancelled.
func (h *Hub) Serve(ctx context.Context, conn *websocket.Conn) {
	ctx, cancel := context.WithCancel(ctx)
	c := &Client{send: make(chan Event, 32), cancel: cancel, hub: h, conn: conn}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		if _, ok := h.clients[c]; ok {
			delete(h.clients, c)
			close(c.send)
		}
		h.mu.Unlock()
		cancel()
		_ = conn.CloseNow()
	}()

	conn.SetReadLimit(1024)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				cancel()
				return
			}
		}
	}()

	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-readDone:
			return
		case ev, ok := <-c.send:
			if !ok {
				_ = conn.Close(websocket.StatusNormalClosure, "closed")
				return
			}
			writeCtx, wcancel := context.WithTimeout(ctx, 10*time.Second)
			raw, err := json.Marshal(ev)
			if err == nil {
				err = conn.Write(writeCtx, websocket.MessageText, raw)
			}
			wcancel()
			if err != nil {
				return
			}
		case <-ping.C:
			pctx, pcancel := context.WithTimeout(ctx, 10*time.Second)
			err := conn.Ping(pctx)
			pcancel()
			if err != nil {
				return
			}
		}
	}
}
