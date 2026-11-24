package social

import redis2 "feed-video/internal/middleware/redis"

// FollowingKey 是关注列表缓存（SET），成员是 vlogger_id。
// 放在 social 包，避免 social 反向 import feed 造成循环依赖。
func FollowingKey(cache *redis2.Client, followerID uint) string {
	return cache.Key("feed:following:%d", followerID)
}
