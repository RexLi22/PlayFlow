package redis

import (
	"context"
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
