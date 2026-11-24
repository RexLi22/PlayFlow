package redis

import (
	"context"
	"errors"
	"strconv"

	"github.com/redis/go-redis/v9"
)

type FollowingStreamsResult struct {
	Following []uint
	Inbox     []ScoredMember
	Outboxes  map[uint][]ScoredMember
}

// FollowingStreams 分两步读取关注流所需的全部有序集合：
//  1. SMEMBERS 取关注作者集合；
//  2. 一次 pipeline 查询收件箱和每个关注作者的发件箱。
//
// 与 Lua 版相比多一次网络往返（SMEMBERS + pipeline），但：
//   - 不依赖 Lua，脚本阻塞和 Cluster 动态 key 问题消失；
//   - 每条命令都能在 MONITOR / 慢日志里单独看到；
//   - 关注数很大时可以分批调用，不必在一个脚本里循环。
func (c *Client) FollowingStreams(
	ctx context.Context,
	followingKey string,
	inboxKey string,
	outboxPrefix string,
	maxScore string,
	count int64,
) (*FollowingStreamsResult, error) {
	if c == nil || c.rdb == nil {
		return nil, errors.New("redis client not initialized")
	}

	following, err := c.SMembersUint(ctx, followingKey)
	if err != nil {
		return nil, err
	}

	result := &FollowingStreamsResult{
		Following: following,
		Outboxes:  make(map[uint][]ScoredMember, len(following)),
	}
	if len(following) == 0 {
		return result, nil
	}

	keys := make([]string, 0, len(following)+1)
	keys = append(keys, inboxKey)
	for _, authorID := range following {
		keys = append(keys, outboxKey(outboxPrefix, authorID))
	}

	streams, err := c.ZRevRangeByScoreMany(ctx, keys, maxScore, count)
	if err != nil {
		return nil, err
	}

	result.Inbox = streams[inboxKey]
	for _, authorID := range following {
		result.Outboxes[authorID] = streams[outboxKey(outboxPrefix, authorID)]
	}
	return result, nil
}

func outboxKey(prefix string, authorID uint) string {
	return prefix + strconv.FormatUint(uint64(authorID), 10)
}

// ZRevRangeByScoreMany 用一次 pipeline 查询多个 ZSET 的 [max, -inf] 区间，
// 每个 key 最多返回 count 条，结果按 key 放进 map。
func (c *Client) ZRevRangeByScoreMany(
	ctx context.Context,
	keys []string,
	max string,
	count int64,
) (map[string][]ScoredMember, error) {
	if c == nil || c.rdb == nil {
		return nil, errors.New("redis client not initialized")
	}

	result := make(map[string][]ScoredMember, len(keys))
	if len(keys) == 0 {
		return result, nil
	}

	pipe := c.rdb.Pipeline()
	cmds := make(map[string]*redis.ZSliceCmd, len(keys))
	for _, key := range keys {
		cmds[key] = pipe.ZRevRangeByScoreWithScores(ctx, key, &redis.ZRangeBy{
			Max:   max,
			Count: count,
		})
	}

	if _, err := pipe.Exec(ctx); err != nil {
		return nil, err
	}

	for key, cmd := range cmds {
		items, err := cmd.Result()
		if err != nil {
			if errors.Is(err, redis.Nil) {
				result[key] = nil
				continue
			}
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
		result[key] = members
	}
	return result, nil
}
