package jwt

import (
	"context"
	"errors"
	"feed-video/internal/account"
	"feed-video/internal/auth"
	redis2 "feed-video/internal/middleware/redis"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func JWTAuth(repo *account.AccountRepo, cache *redis2.Client) gin.HandlerFunc {
	return func(c *gin.Context) {
		//strings.Fields 按任意空白字符分割
		parts := strings.Fields(c.GetHeader("Authorization"))
		if len(parts) != 2 || parts[0] != "Bearer" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "missing or invalid authorization header"})
			return
		}
		tokenString := parts[1]
		//AbortWithStatusJSON：写响应并阻断后续 Gin 处理链。
		//return：结束当前 Go 函数。
		claims, err := auth.ParseToken(tokenString)
		if err != nil {
			if errors.Is(err, auth.ErrInvalidToken) {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
					"error": "invalid or expired token",
				})
			} else {
				log.Printf("JWT configuration error: %v", err)
				c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
					"error": "internal server error",
				})
			}
			return
		}

		if cache != nil {
			cacheCtx, cancel := context.WithTimeout(c.Request.Context(), 50*time.Millisecond)
			cacheToken, cacheErr := cache.GetBytes(cacheCtx, cache.Key("account:%d", claims.AccountID))
			cancel()
			if cacheErr == nil && string(cacheToken) == tokenString {
				c.Set("username", claims.Username)
				c.Set("accountID", claims.AccountID)
				c.Set("accessToken", tokenString)
				c.Set("authSource", "redis")
				c.Next()
				return
			}
			if cacheErr != nil && !redis2.IsMiss(cacheErr) {
				log.Printf("read login cache: %v", cacheErr)
			}
		}

		accountInfo, err := repo.FindByID(c.Request.Context(), claims.AccountID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "token has been revoked",
			})
			return
		}
		if err != nil {
			log.Printf("check login state: %v", err)
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{
				"error": "authentication storage unavailable",
			})
			return
		}
		if accountInfo.Token == "" || accountInfo.Token != tokenString {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "token has been revoked",
			})
			return
		}

		if cache != nil {
			cacheCtx, cancel := context.WithTimeout(c.Request.Context(), 50*time.Millisecond)
			cacheErr := cache.SetBytes(
				cacheCtx,
				cache.Key("account:%d", accountInfo.ID),
				[]byte(accountInfo.Token),
				account.LoginStateCacheTTL,
			)
			cancel()
			if cacheErr != nil {
				log.Printf("refill login cache: %v", cacheErr)
			}
		}

		c.Set("username", accountInfo.Username)
		c.Set("accountID", accountInfo.ID)
		c.Set("accessToken", tokenString)
		c.Set("authSource", "mysql")
		c.Next()
	}
}
