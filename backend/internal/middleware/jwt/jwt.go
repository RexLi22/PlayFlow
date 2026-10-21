package jwt

import (
	"errors"
	"feed-video/internal/account"
	"feed-video/internal/auth"
	"log"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func JWTAuth(repo *account.AccountRepo) gin.HandlerFunc {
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

		c.Set("username", accountInfo.Username)
		c.Set("accountID", accountInfo.ID)
		c.Next()
	}
}
