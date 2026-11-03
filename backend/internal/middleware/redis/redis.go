package redis

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"feed-video/internal/config"
	"net"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

type Client struct {
	rdb *redis.Client
}

func NewFromConfig(cfg config.RedisConfig) *Client {
	rdb := redis.NewClient(&redis.Options{
		Addr:                  net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		Password:              cfg.Password,
		DB:                    cfg.DB,
		DialTimeout:           500 * time.Millisecond, //连接建立超时
		ReadTimeout:           500 * time.Millisecond, //网络读写超时
		WriteTimeout:          500 * time.Millisecond,
		ContextTimeoutEnabled: true, //让命令考虑 Context 的截止时间
		MaxRetries:            -1,   //关闭命令自动重试，方便后续及时回退到数据库
	})

	return &Client{rdb: rdb}
}

func (c *Client) Pong(ctx context.Context) error {
	if c == nil || c.rdb == nil {
		return errors.New("redis client not initialized")
	}
	return c.rdb.Ping(ctx).Err()
}

func (c *Client) Close() error {
	if c == nil || c.rdb == nil {
		return nil
	}
	return c.rdb.Close()
}

// 定义了一个 Redis Lua 脚本，用于安全地释放分布式锁。
// 它的核心作用是：只有锁的持有者（value 匹配）才能删除锁，防止误删别人的锁。
// redis.call("GET", KEYS[1])：读取当前锁的 value。
var unlockScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
  return redis.call("DEL", KEYS[1])
else
  return 0
end
`)

func randToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// Lock 用 SETNX 抢一个带过期时间的锁；ok=false 表示别人已经持有。
func (c *Client) Lock(ctx context.Context, key string, ttl time.Duration) (token string, ok bool, err error) {
	if c == nil || c.rdb == nil {
		return "", false, nil
	}
	token, err = randToken(16)
	if err != nil {
		return "", false, err
	}
	ok, err = c.rdb.SetNX(ctx, key, token, ttl).Result()
	return token, ok, err
}

// Unlock 只有 token 与锁值一致时才删除，避免误删别人的锁。
func (c *Client) Unlock(ctx context.Context, key string, token string) error {
	if c == nil || c.rdb == nil {
		return nil
	}
	_, err := unlockScript.Run(ctx, c.rdb, []string{key}, token).Result()
	return err
}
