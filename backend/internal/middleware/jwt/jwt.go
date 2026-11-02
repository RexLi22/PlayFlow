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
		tokenString, ok := bearerToken(c)
		if !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "missing or invalid authorization header"})
			return
		}
		claims, ok := parseClaims(c, tokenString)
		if !ok {
			return
		}
		if !verifyLoginState(c, repo, cache, claims, tokenString) {
			return
		}
		c.Next()
	}
}

// SoftJWTAuth 给公开接口用：没带 Authorization 就当匿名；
// 带了就按正常规则校验——格式错或 Token 无效仍然 401，避免"过期 token 静默变匿名"造成难查的状态错乱。
func SoftJWTAuth(repo *account.AccountRepo, cache *redis2.Client) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.GetHeader("Authorization") == "" {
			c.Next()
			return
		}

		tokenString, ok := bearerToken(c)
		if !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "missing or invalid authorization header"})
			return
		}
		claims, ok := parseClaims(c, tokenString)
		if !ok {
			return
		}
		if !verifyLoginState(c, repo, cache, claims, tokenString) {
			return
		}
		c.Next()
	}
}

// bearerToken 从 Header 取 "Bearer <token>"；格式不对返回 false。
func bearerToken(c *gin.Context) (string, bool) {
	parts := strings.Fields(c.GetHeader("Authorization"))
	if len(parts) != 2 || parts[0] != "Bearer" {
		return "", false
	}
	return parts[1], true
}

// parseClaims 解析 JWT；失败时写好 401/500 响应，返回 false。
func parseClaims(c *gin.Context, tokenString string) (*auth.Claims, bool) {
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
		return nil, false
	}
	return claims, true
}

// verifyLoginState 确认"这个 token 仍是该账号当前有效的登录凭证"；成功时写入请求上下文。
func verifyLoginState(
	c *gin.Context,
	repo *account.AccountRepo,
	cache *redis2.Client,
	claims *auth.Claims,
	tokenString string,
) bool {
	if cache != nil {
		cacheCtx, cancel := context.WithTimeout(c.Request.Context(), 50*time.Millisecond)
		cacheToken, cacheErr := cache.GetBytes(cacheCtx, cache.Key("account:%d", claims.AccountID))
		cancel()
		if cacheErr == nil && string(cacheToken) == tokenString {
			c.Set("username", claims.Username)
			c.Set("accountID", claims.AccountID)
			c.Set("accessToken", tokenString)
			c.Set("authSource", "redis")
			return true
		}
		if cacheErr != nil && !redis2.IsMiss(cacheErr) {
			log.Printf("read login cache: %v", cacheErr)
		}
	}

	accountInfo, err := repo.FindByID(c.Request.Context(), claims.AccountID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "token has been revoked"})
		return false
	}
	if err != nil {
		log.Printf("check login state: %v", err)
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{
			"error": "authentication storage unavailable",
		})
		return false
	}
	if accountInfo.Token == "" || accountInfo.Token != tokenString {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "token has been revoked"})
		return false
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
	return true
}
