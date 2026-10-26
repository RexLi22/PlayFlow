package http

import (
	"context"
	"feed-video/internal/account"
	"feed-video/internal/middleware/jwt"
	redis2 "feed-video/internal/middleware/redis"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func SetRouter(database *gorm.DB, cache *redis2.Client) *gin.Engine {
	r := gin.Default()
	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(200, gin.H{"status": "ok"})
	})

	r.GET("/readyz", func(c *gin.Context) {
		//1. 获取底层连接池。
		//2. 基于本次请求创建一个最多等待一秒的 context。
		//3. 调用 `PingContext` 探测数据库。
		//4. 成功返回 `200`，失败返回 `503`。
		//5. 函数结束时调用 `cancel` 释放相关资源。
		sqlDB, err := database.DB()
		if err != nil {
			c.JSON(503, gin.H{
				"status":   "not_ready",
				"database": "unavailable",
			})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), time.Second)
		defer cancel()
		err = sqlDB.PingContext(ctx)
		if err != nil {
			c.JSON(503, gin.H{
				"status":   "not_ready",
				"database": "unavailable",
			})
			return
		}
		c.JSON(200, gin.H{
			"status":   "ready",
			"database": "ok",
		})
	})

	accountRepository := account.NewAccountRepo(database)
	accountService := account.NewAccountService(accountRepository, cache)
	accountHandler := account.NewAccountHandler(accountService)

	accountGroup := r.Group("/account")
	accountGroup.POST("/register", accountHandler.CreateAccount)
	accountGroup.POST("/login", accountHandler.Login)
	accountGroup.POST("/refresh", accountHandler.Refresh)

	protectedAccountGroup := accountGroup.Group("")
	protectedAccountGroup.Use(jwt.JWTAuth(accountRepository, cache))
	protectedAccountGroup.GET("/me", func(c *gin.Context) {
		c.JSON(200, gin.H{
			"username":   c.GetString("username"),
			"account_id": c.GetUint("accountID"),
			"authSource": c.GetString("authSource"),
		})
	})
	protectedAccountGroup.POST("/logout", accountHandler.Logout)

	return r
}
