package redis

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

func (c *Client) Key(format string, args ...any) string {
	return "v1:" + fmt.Sprintf(format, args...)
}

func (c *Client) GetBytes(ctx context.Context, key string) ([]byte, error) {
	if c == nil || c.rdb == nil {
		return nil, errors.New("redis client not initialized")
	}
	return c.rdb.Get(ctx, key).Bytes()
}

func (c *Client) SetBytes(
	ctx context.Context,
	key string,
	value []byte,
	ttl time.Duration,
) error {
	if c == nil || c.rdb == nil {
		return errors.New("redis client not initialized")
	}
	if ttl <= 0 {
		return errors.New("cache TTL must be positive")
	}
	return c.rdb.Set(ctx, key, value, ttl).Err()
}

func IsMiss(err error) bool {
	return errors.Is(err, redis.Nil)
}

func (c *Client) Del(ctx context.Context, key string) error {
	if c == nil || c.rdb == nil {
		return errors.New("redis client not initialized")
	}
	return c.rdb.Del(ctx, key).Err()
}
