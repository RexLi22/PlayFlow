package redis

import (
	"context"
	"errors"
	"fmt"
	"strconv"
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

// DelByPattern 用 SCAN 找出匹配的 key 并逐个删除。
func (c *Client) DelByPattern(ctx context.Context, pattern string) error {
	if c == nil || c.rdb == nil {
		return nil
	}

	//只返回符合 glob 模式的 key
	//COUNT 只是“期望每次返回多少”，并不保证精确数量
	//cursor起始游标。第一次遍历必须传 0
	//scan返回一个 *ScanCmd，它封装了本次扫描的结果（一批 key 和下一个游标）
	//.Iterator()返回一个 *ScanIterator。它的作用是把“手动循环 SCAN 直到游标归零”的逻辑自动化
	iter := c.rdb.Scan(ctx, 0, pattern, 0).Iterator()
	for iter.Next(ctx) {
		_ = c.rdb.Del(ctx, iter.Val()) //iter.Val()返回当前迭代位置的 key 字符串
	}
	return iter.Err()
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

// ZincrBy 对有序集合（Sorted Set）中指定成员的分数（score）进行增量操作
// key 不存在：会创建一个新的有序集合，并将指定的 member 作为该集合的唯一成员，其初始分数即为 increment 的值
// key 存在，但 member 不存在：会将该 member 添加到集合中，分数同样为 increment（相当于其原分数为 0.0）
// key 存在，但类型不是有序集合：此时命令会返回一个错误，而不会执行创建操作。
func (c *Client) ZincrBy(
	ctx context.Context,
	key string,
	member string,
	increment float64,
) error {
	if c == nil || c.rdb == nil {
		return errors.New("redis client not initialized")
	}
	return c.rdb.ZIncrBy(ctx, key, increment, member).Err()
}

// Expire 为指定的 key 设置过期时间
func (c *Client) Expire(ctx context.Context, key string, ttl time.Duration) error {
	if c == nil || c.rdb == nil {
		return errors.New("redis client not initialized")
	}
	return c.rdb.Expire(ctx, key, ttl).Err()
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

func (c *Client) Exists(ctx context.Context, key string) (bool, error) {
	if c == nil || c.rdb == nil {
		return false, errors.New("redis client not initialized")
	}
	n, err := c.rdb.Exists(ctx, key).Result()
	return n > 0, err
}

// ZUnionStore 把多个有序集合（Sorted Set）按指定聚合方式求并集，结果存入目标 key dst
func (c *Client) ZUnionStore(
	ctx context.Context,
	dst string,
	keys []string,
	aggregate string,
) error {
	if c == nil || c.rdb == nil {
		return errors.New("redis client not initialized")
	}
	return c.rdb.ZUnionStore(ctx, dst, &redis.ZStore{
		Keys:      keys,
		Aggregate: aggregate, //聚合方式："SUM" / "MIN" / "MAX"
	}).Err()
}

// ZRevRange 按 score 从高到低取出有序集合中指定排名区间内的成员（只返回 member，不返回 score）
func (c *Client) ZRevRange(ctx context.Context, key string, start, stop int64) ([]string, error) {
	if c == nil || c.rdb == nil {
		return nil, errors.New("redis client not initialized")
	}
	return c.rdb.ZRevRange(ctx, key, start, stop).Result()
}

type ZAddEntry struct {
	Key    string
	Score  float64
	Member string
}

// ZAddMany 用一次 pipeline 批量写多个 ZSET，并在每个 key 上裁掉最旧的条目。
func (c *Client) ZAddMany(ctx context.Context, entries []ZAddEntry, keep int64) error {
	if c == nil || c.rdb == nil {
		return errors.New("redis client not initialized")
	}
	if len(entries) == 0 {
		return nil
	}
	if keep <= 0 {
		return errors.New("keep must be positive")
	}

	pipe := c.rdb.Pipeline()
	for _, e := range entries {
		pipe.ZAdd(ctx, e.Key, redis.Z{Score: e.Score, Member: e.Member})
		pipe.ZRemRangeByRank(ctx, e.Key, 0, -keep-1)
	}
	_, err := pipe.Exec(ctx)
	return err
}

func (c *Client) SAdd(ctx context.Context, key string, members ...uint) error {
	if c == nil || c.rdb == nil {
		return errors.New("redis client not initialized")
	}
	values := make([]any, 0, len(members))
	for _, member := range members {
		if member == 0 {
			continue
		}
		values = append(values, strconv.FormatUint(uint64(member), 10))
	}
	if len(values) == 0 {
		return nil
	}
	return c.rdb.SAdd(ctx, key, values...).Err()
}

func (c *Client) SRem(ctx context.Context, key string, members ...uint) error {
	if c == nil || c.rdb == nil {
		return errors.New("redis client not initialized")
	}
	values := make([]any, 0, len(members))
	for _, member := range members {
		if member == 0 {
			continue
		}
		values = append(values, strconv.FormatUint(uint64(member), 10))
	}
	if len(values) == 0 {
		return nil
	}
	return c.rdb.SRem(ctx, key, values...).Err()
}

func (c *Client) SMembersUint(ctx context.Context, key string) ([]uint, error) {
	if c == nil || c.rdb == nil {
		return nil, errors.New("redis client not initialized")
	}
	values, err := c.rdb.SMembers(ctx, key).Result()
	if err != nil {
		return nil, err
	}
	ids := make([]uint, 0, len(values))
	for _, value := range values {
		id, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			continue
		}
		ids = append(ids, uint(id))
	}
	return ids, nil
}
