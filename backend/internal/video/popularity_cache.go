package video

import (
	"context"
	redis2 "feed-video/internal/middleware/redis"
	"strconv"
	"time"
)

// UpdatePopularityCache 更新视频热度缓存：
// 1) 失效详情/实体缓存；2) 把变化写进当前分钟的 ZSET，key 保留 2 小时。
func UpdatePopularityCache(ctx context.Context, cache *redis2.Client, id uint, change int64) {
	if cache == nil || id == 0 || change == 0 {
		return
	}
	_ = cache.Del(context.Background(), cache.Key("video:detail:id=%d", id))
	_ = cache.Del(context.Background(), cache.Key("video:entity:%d", id))

	now := time.Now().UTC().Truncate(time.Minute)
	windowKey := cache.Key("hot:video:1m:%s", now.Format("200601021504"))
	member := strconv.FormatUint(uint64(id), 10)

	opCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()

	_ = cache.ZincrBy(opCtx, windowKey, member, float64(change))
	_ = cache.Expire(opCtx, windowKey, 2*time.Hour)
}
