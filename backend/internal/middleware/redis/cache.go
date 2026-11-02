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

func (c *Client) ZAdd(
	ctx context.Context,
	key string,
	score float64,
	member string,
) error {
	if c == nil || c.rdb == nil {
		return errors.New("redis client not initialized")
	}
	return c.rdb.ZAdd(ctx, key, redis.Z{Score: score, Member: member}).Err()
}

// ZRemRangeByRank 按排名删区间。0 到 -1001 表示"从最小 score 开始，删到倒数第 1001 个"，也就是只留最近 1000 条。
func (c *Client) ZRemRangeByRank(
	ctx context.Context,
	key string,
	start int64,
	stop int64,
) error {
	if c == nil || c.rdb == nil {
		return errors.New("redis client not initialized")
	}
	return c.rdb.ZRemRangeByRank(ctx, key, start, stop).Err()
}

func (c *Client) ZRevRangeByScore(
	ctx context.Context,
	key string,
	max string,
	count int64,
) ([]string, error) {
	if c == nil || c.rdb == nil {
		return nil, errors.New("redis client not initialized")
	}
	//首页 max = "+inf"（全部），翻页 max = 上一页最后一条的毫秒 - 1，从而实现"严格早于游标"。
	return c.rdb.ZRevRangeByScore(ctx, key, &redis.ZRangeBy{
		Max:   max,
		Count: count,
	}).Result()
}

// MGetBytes 一次取多个 key；返回切片与 keys 一一对应，未命中的位置为 nil。
func (c *Client) MGetBytes(ctx context.Context, keys ...string) ([][]byte, error) {
	if c == nil || c.rdb == nil {
		return nil, errors.New("redis client not initialized")
	}

	values, err := c.rdb.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, err
	}

	result := make([][]byte, len(values))
	for i, value := range values {
		str, ok := value.(string)
		if !ok {
			continue // nil（不存在）或非字符串，保持 nil 表示未命中
		}
		result[i] = []byte(str)
	}
	return result, nil
}

// ScoredMember 是带 score 的 ZSET 成员。
type ScoredMember struct {
	Member string
	Score  float64
}

// ZRevRangeByScoreWithScores 按 score 倒序取成员，并带回 score。
// 同一 score 内 Redis 按 member 字典序倒序返回，这是复合游标的定位基础。
func (c *Client) ZRevRangeByScoreWithScores(
	ctx context.Context,
	key string,
	max string,
	count int64,
) ([]ScoredMember, error) {
	if c == nil || c.rdb == nil {
		return nil, errors.New("redis client not initialized")
	}

	items, err := c.rdb.ZRevRangeByScoreWithScores(ctx, key, &redis.ZRangeBy{
		Max:   max,
		Count: count,
	}).Result()
	if err != nil {
		return nil, err
	}

	members := make([]ScoredMember, 0, len(items))
	for _, item := range items {
		member, ok := item.Member.(string)
		if !ok {
			continue
		}
		members = append(members, ScoredMember{Member: member, Score: item.Score})
	}
	return members, nil
}
