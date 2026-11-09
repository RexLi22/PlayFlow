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

// 分布式令牌桶：一个 Hash 存桶状态。
// tokens = 当前令牌数，ts = 上次结算的 Redis 毫秒时间。
// 读状态、按流逝时间补充、扣减、回写全部在一次 Lua 调用里完成，
// Redis 原子执行，多个实例共享同一个桶时不会超发。
var takeTokenScript = redis.NewScript(`
local key = KEYS[1]
local capacity = tonumber(ARGV[1])
local refillPerSecond = tonumber(ARGV[2])
local ttlMs = tonumber(ARGV[3])

-- 用 Redis 服务器时间，避免各实例本机时钟不一致
local t = redis.call("TIME")
local nowMs = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)

-- 字段不存在时 HMGET 返回 false，tonumber(false) 得到 nil
local state = redis.call("HMGET", key, "tokens", "ts")
local tokens = tonumber(state[1])
local lastMs = tonumber(state[2])

-- 新桶从满桶开始
if tokens == nil or lastMs == nil then
  tokens = capacity
  lastMs = nowMs
end

-- 按流逝时间补充，最多补到容量
local elapsedMs = nowMs - lastMs
if elapsedMs < 0 then
  elapsedMs = 0
end
tokens = math.min(capacity, tokens + elapsedMs * refillPerSecond / 1000)

local allowed = 0
if tokens >= 1 then
  tokens = tokens - 1
  allowed = 1
end

-- 拒绝时也要更新 ts，否则下次会把同一段时间重复补充
redis.call("HSET", key, "tokens", tostring(tokens), "ts", string.format("%.0f", nowMs))
-- TTL 覆盖"从空桶到满桶"的时间；桶闲置到期时已经补满，重置不会放宽限额
redis.call("PEXPIRE", key, ttlMs)

return allowed
`)

// TakeToken 从 key 对应的令牌桶尝试取 1 枚令牌。
// 返回 true 表示放行；Redis 未初始化时也返回 true，保持原有 fail-open 行为。
func (c *Client) TakeToken(
	ctx context.Context,
	key string,
	capacity int64,
	refillPerSecond float64,
	ttl time.Duration,
) (bool, error) {
	if c == nil || c.rdb == nil {
		return true, nil
	}
	allowed, err := takeTokenScript.Run(
		ctx,
		c.rdb,
		[]string{key},
		capacity,
		refillPerSecond,
		ttl.Milliseconds(),
	).Int64()
	if err != nil {
		return false, err
	}
	return allowed == 1, nil
}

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
