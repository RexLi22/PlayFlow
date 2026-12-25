package redis

import (
	"context"
	"github.com/redis/go-redis/v9"
	"strconv"
	"time"
)

func (c *Client) MarkCooldown(ctx context.Context, key string, ttl time.Duration) error {
	if ttl <= 0 {
		return nil
	}
	return c.rdb.SetNX(ctx, key, 1, ttl).Err()
}

// 标记和加分在同一次脚本中完成。过期时间按事件发生时的分钟桶计算，重试不延长窗口。
var launchHeat = redis.NewScript(`
if redis.call("EXISTS",KEYS[1]) == 1 then return 0 end
redis.call("ZINCRBY",KEYS[2],ARGV[1],ARGV[2])
redis.call("EXPIREAT",KEYS[2],ARGV[3])
redis.call("SET",KEYS[1],1,"EXAT",ARGV[3])
return 1
`)

func (c *Client) ApplyLaunchHeat(ctx context.Context, eventID, gameID uint, change int64, at time.Time) error {
	if err := c.rdb.Del(ctx, c.Key("game:detail:id=%d", gameID), c.Key("game:entity:%d", gameID)).Err(); err != nil {
		return err
	}
	minute := at.UTC().Truncate(time.Minute)
	deadline := minute.Add(2 * time.Hour)
	if change == 0 || !time.Now().Before(deadline) {
		return nil
	}
	return launchHeat.Run(ctx, c.rdb, []string{
		c.Key("play:applied:%d", eventID), c.Key("hot:game:1m:%s", minute.Format("200601021504")),
	}, change, strconv.FormatUint(uint64(gameID), 10), deadline.Unix()).Err()
}
