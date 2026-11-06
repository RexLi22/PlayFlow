package http

import (
	"context"
	"feed-video/internal/account"
	"feed-video/internal/feed"
	"feed-video/internal/middleware/jwt"
	"feed-video/internal/middleware/rabbitmq"
	redis2 "feed-video/internal/middleware/redis"
	social2 "feed-video/internal/social"
	"feed-video/internal/video"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func SetRouter(database *gorm.DB,
	cache *redis2.Client,
	likeMQ *rabbitmq.LikeMQ,
	commentMQ *rabbitmq.CommentMQ,
	socialMQ *rabbitmq.SocialMQ,
	popularityMQ *rabbitmq.PopularityMQ) *gin.Engine {
	r := gin.Default()
	//设置 multipart 文件解析的内存阈值
	r.MaxMultipartMemory = 8 << 20
	//把 /static 映射到上传根目录，让保存的文件能够通过 HTTP 访问
	r.Static("/static", video.UploadRoot)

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

	videoRepository := video.NewVideoRepo(database)
	videoService := video.NewVideoService(videoRepository)
	videoHandler := video.NewVideoHandler(videoService)
	chunkHandler := video.NewChunkUploadHandler(cache)

	videoGroup := r.Group("/video")
	videoGroup.POST("/getDetail", videoHandler.GetVideoDetail)

	protectedVideoGroup := videoGroup.Group("")
	protectedVideoGroup.Use(jwt.JWTAuth(accountRepository, cache))
	protectedVideoGroup.POST("/uploadVideo", videoHandler.UploadVideo)
	protectedVideoGroup.POST("/uploadCover", videoHandler.UploadCover)
	protectedVideoGroup.POST("/publish", videoHandler.PublishVideo)

	protectedVideoGroup.POST("/chunk/init", chunkHandler.InitChunkUpload)
	protectedVideoGroup.POST("/chunk/upload", chunkHandler.UploadChunk)
	protectedVideoGroup.POST("/chunk/status", chunkHandler.ChunkStatus)
	protectedVideoGroup.POST("/chunk/complete", chunkHandler.CompleteChunkUpload)

	likeRepository := video.NewLikeRepo(database)
	likeService := video.NewLikeService(likeRepository, videoRepository, cache, likeMQ, popularityMQ)
	likeHandler := video.NewLikeHandler(likeService)

	likeGroup := r.Group("/like")
	protectedLikeGroup := likeGroup.Group("")
	protectedLikeGroup.Use(jwt.JWTAuth(accountRepository, cache))
	protectedLikeGroup.POST("/like", likeHandler.Like)
	protectedLikeGroup.POST("/unlike", likeHandler.Unlike)
	protectedLikeGroup.GET("/isLiked", likeHandler.IsLiked)

	commentRepository := video.NewCommentRepo(database)
	commentService := video.NewCommentService(commentRepository, videoRepository, cache, commentMQ, popularityMQ)
	commentHandler := video.NewCommentHandler(commentService, accountService)

	commentGroup := r.Group("/comment")
	commentGroup.POST("/listAll", commentHandler.GetAllComments)
	protectedCommentGroup := commentGroup.Group("")
	protectedCommentGroup.Use(jwt.JWTAuth(accountRepository, cache))
	protectedCommentGroup.POST("/publish", commentHandler.PublishComment)
	protectedCommentGroup.POST("/delete", commentHandler.DeleteComment)

	socialRepository := social2.NewSocialRepo(database)
	socialService := social2.NewSocialService(socialRepository, accountRepository, socialMQ, cache)
	socialHandler := social2.NewSocialHandler(socialService)

	socialGroup := r.Group("/social")
	protectedSocialGroup := socialGroup.Group("")
	protectedSocialGroup.Use(jwt.JWTAuth(accountRepository, cache))
	protectedSocialGroup.POST("/follow", socialHandler.Follow)
	protectedSocialGroup.POST("/unfollow", socialHandler.Unfollow)
	protectedSocialGroup.POST("/getAllFollowers", socialHandler.GetAllFollowers)
	protectedSocialGroup.POST("/getAllVloggers", socialHandler.GetAllVloggers)
	protectedSocialGroup.POST("/getCounts", socialHandler.GetCounts)

	feedRepository := feed.NewFeedRepo(database)
	feedService := feed.NewFeedService(feedRepository, likeRepository, cache)
	feedHandler := feed.NewFeedHandler(feedService)

	feedGroup := r.Group("/feed")
	feedGroup.Use(jwt.SoftJWTAuth(accountRepository, cache))
	feedGroup.POST("/listLatest", feedHandler.ListLatest)
	feedGroup.POST("/listLikesCount", feedHandler.ListLikesCount)
	feedGroup.POST("/listByPopularity", feedHandler.ListByPopularity)
	feedGroup.POST("/listByTag", feedHandler.ListByTag)

	protectedFeedGroup := feedGroup.Group("")
	protectedFeedGroup.Use(jwt.JWTAuth(accountRepository, cache))
	protectedFeedGroup.POST("/listByFollowing", feedHandler.ListByFollowing)

	return r
}
