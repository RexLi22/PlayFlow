package feed

import redis2 "feed-video/internal/middleware/redis"

const (
	InboxKeepCount  = 1000
	OutboxKeepCount = 1000
)

// ZSetMember 复用全局时间线的 20 位补零格式。
func ZSetMember(id uint) string {
	return timelineMember(id)
}

func InboxKey(cache *redis2.Client, accountID uint) string {
	return cache.Key("feed:inbox:%d", accountID)
}

func OutboxKey(cache *redis2.Client, accountID uint) string {
	return cache.Key("feed:outbox:%d", accountID)
}
