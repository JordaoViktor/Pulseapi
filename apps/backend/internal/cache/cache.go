package cache

import (
	"context"
	"encoding/json"
	"time"

	"github.com/redis/go-redis/v9"
)

// Cache is an optional rebuildable accelerator. A nil client makes all operations no-ops.
type Cache struct {
	Client *redis.Client
	TTL    time.Duration
}

func New(redisURL string) (*Cache, error) {
	if redisURL == "" {
		return &Cache{TTL: 30 * time.Second}, nil
	}
	opts, err := redis.ParseURL(redisURL)
	if err != nil {
		return nil, err
	}
	return &Cache{Client: redis.NewClient(opts), TTL: 30 * time.Second}, nil
}

func (c *Cache) Close() error {
	if c == nil || c.Client == nil {
		return nil
	}
	return c.Client.Close()
}

func (c *Cache) GetJSON(ctx context.Context, key string, dest any) bool {
	if c == nil || c.Client == nil {
		return false
	}
	raw, err := c.Client.Get(ctx, key).Bytes()
	if err != nil {
		return false
	}
	return json.Unmarshal(raw, dest) == nil
}

func (c *Cache) SetJSON(ctx context.Context, key string, val any) error {
	if c == nil || c.Client == nil {
		return nil
	}
	raw, err := json.Marshal(val)
	if err != nil {
		return err
	}
	ttl := c.TTL
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	return c.Client.Set(ctx, key, raw, ttl).Err()
}

func (c *Cache) DeletePattern(ctx context.Context, pattern string) {
	if c == nil || c.Client == nil {
		return
	}
	var cursor uint64
	for {
		keys, next, err := c.Client.Scan(ctx, cursor, pattern, 100).Result()
		if err != nil {
			return
		}
		if len(keys) > 0 {
			_ = c.Client.Del(ctx, keys...).Err()
		}
		cursor = next
		if cursor == 0 {
			return
		}
	}
}

func MetricsKey(monitorID, window string, configVersion int) string {
	return "pulseapi:cache:metrics:" + monitorID + ":" + window + ":" + itoa(configVersion)
}

func OverviewKey(window string) string {
	return "pulseapi:cache:overview:" + window
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
