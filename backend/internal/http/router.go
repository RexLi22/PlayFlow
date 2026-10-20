package http

import (
	"context"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func SetRouter(database *gorm.DB) *gin.Engine {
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

	return r
}
