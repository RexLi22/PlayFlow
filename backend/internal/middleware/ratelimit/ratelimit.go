package ratelimit

import (
	redis2 "feed-video/internal/middleware/redis"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

type KeyFunc func(*gin.Context) (string, bool)

func Limit(
	cache *redis2.Client,
	keyPrefix string,
	maxRequests int64,
	window time.Duration,
	keyFunc KeyFunc,
) gin.HandlerFunc {
	return func(c *gin.Context) {
		if cache == nil || keyFunc == nil || maxRequests <= 0 || window <= 0 {
			c.Next()
			return
		}

		subject, ok := keyFunc(c)
		if !ok {
			c.Next()
			return
		}

		key := buildKey(keyPrefix, subject)

		// 把"每窗口 N 次"换算成令牌桶：容量 N，每秒补充 N/window 枚。
		ratePerSecond := float64(maxRequests) / window.Seconds()
		// 满桶时间正好是 window；多留 1 秒，避免 key 在补满前过期。
		ttl := window + time.Second

		allowed, err := cache.TakeToken(
			c.Request.Context(),
			key,
			maxRequests,
			ratePerSecond,
			ttl,
		)
		if err != nil {
			// 限流存储不可用时放行，避免 Redis 故障拖垮业务
			c.Next()
			return
		}
		if !allowed {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"error": "too many requests",
			})
			return
		}
		c.Next()
	}
}

func buildKey(keyPrefix, subject string) string {
	keyPrefix = strings.TrimSpace(keyPrefix)
	if keyPrefix == "" {
		keyPrefix = "default"
	}
	return fmt.Sprintf("feedsystem:ratelimit:tb:%s:%s", keyPrefix, strings.TrimSpace(subject))
}

func KeyByIP(c *gin.Context) (string, bool) {
	ip := strings.TrimSpace(c.ClientIP())
	if ip == "" {
		return "", false
	}
	return ip, true
}

func KeyByAccount(c *gin.Context) (string, bool) {
	accountID := c.GetUint("accountID")
	if accountID == 0 {
		return "", false
	}
	return strconv.FormatUint(uint64(accountID), 10), true
}
