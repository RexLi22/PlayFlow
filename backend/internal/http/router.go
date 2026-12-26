package http

import (
	"context"
	"embed"
	"log"
	"net/http"
	"playflow/internal/account"
	"playflow/internal/feed"
	"playflow/internal/game"
	"playflow/internal/message"
	"playflow/internal/middleware/jwt"
	"playflow/internal/middleware/rabbitmq"
	"playflow/internal/middleware/ratelimit"
	redis2 "playflow/internal/middleware/redis"
	social2 "playflow/internal/social"
	"playflow/internal/storage"
	"playflow/internal/worker"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

//go:embed static/default-cover.jpg
var defaultCover embed.FS

func SetRouter(database *gorm.DB, store *storage.Store,
	cache *redis2.Client,
	rmq *rabbitmq.Client,
	likeMQ *rabbitmq.LikeMQ,
	commentMQ *rabbitmq.CommentMQ,
	socialMQ *rabbitmq.SocialMQ,
	popularityMQ *rabbitmq.PopularityMQ) *gin.Engine {
	r := gin.Default()

	if err := r.SetTrustedProxies(nil); err != nil {
		log.Printf("SetTrustedProxies failed: %v", err)
	}
	r.MaxMultipartMemory = 8 << 20

	loginLimiter := ratelimit.Limit(cache, "account_login", 10, time.Minute, ratelimit.KeyByIP)
	registerLimiter := ratelimit.Limit(cache, "account_register", 5, time.Hour, ratelimit.KeyByIP)

	likeLimiter := ratelimit.Limit(cache, "like_write", 30, time.Minute, ratelimit.KeyByAccount)
	commentLimiter := ratelimit.Limit(cache, "comment_write", 10, time.Minute, ratelimit.KeyByAccount)
	socialLimiter := ratelimit.Limit(cache, "social_write", 20, time.Minute, ratelimit.KeyByAccount)

	//设置 multipart 文件解析的内存阈值
	r.MaxMultipartMemory = 8 << 20
	// 只公开头像和封面，分片及游戏包不允许由主站静态路由访问。
	r.Static("/static/avatars", game.UploadRoot+"/avatars")
	r.Static("/static/covers", game.UploadRoot+"/covers")
	r.StaticFileFS(game.DefaultCoverURL, game.DefaultCoverURL, http.FS(defaultCover))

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
	accountGroup.POST("/register", registerLimiter, accountHandler.CreateAccount)
	accountGroup.POST("/login", loginLimiter, accountHandler.Login)
	accountGroup.POST("/changePassword", accountHandler.ChangePassword)
	accountGroup.POST("/findByID", accountHandler.FindByID)
	accountGroup.POST("/findByUsername", accountHandler.FindByUsername)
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
	protectedAccountGroup.POST("/rename", accountHandler.Rename)
	protectedAccountGroup.POST("/uploadAvatar", accountHandler.UploadAvatar)
	protectedAccountGroup.POST("/updateProfile", accountHandler.UpdateProfile)

	gameRepository := game.NewGameRepo(database)
	gameService := game.NewGameService(gameRepository, cache)
	packages := &game.Packages{DB: database, Store: store}
	gameHandler := game.NewGameHandler(gameService, packages)
	chunkHandler := game.NewChunkUploadHandler(cache, packages)

	gameGroup := r.Group("/game")
	player := &game.Player{DB: database, Store: store, Cache: cache}
	gameGroup.POST("/play", jwt.SoftJWTAuth(accountRepository, cache), player.Launch)
	gameGroup.POST("/listByAuthorID", gameHandler.ListByAuthorID)
	gameGroup.POST("/getDetail", gameHandler.GetGameDetail)

	protectedGameGroup := gameGroup.Group("")
	protectedGameGroup.Use(jwt.JWTAuth(accountRepository, cache))
	protectedGameGroup.POST("/packageStatus", packages.Status)
	protectedGameGroup.POST("/uploadGame", gameHandler.UploadGame)
	protectedGameGroup.POST("/uploadCover", gameHandler.UploadCover)
	protectedGameGroup.POST("/publish", gameHandler.PublishGame)
	protectedGameGroup.POST("/updateVersion", gameHandler.UpdateVersion)
	protectedGameGroup.POST("/rollbackVersion", gameHandler.RollbackVersion)
	protectedGameGroup.POST("/listVersions", gameHandler.ListVersions)

	protectedGameGroup.POST("/chunk/init", chunkHandler.InitChunkUpload)
	protectedGameGroup.POST("/chunk/upload", chunkHandler.UploadChunk)
	protectedGameGroup.POST("/chunk/status", chunkHandler.ChunkStatus)
	protectedGameGroup.POST("/chunk/complete", chunkHandler.CompleteChunkUpload)

	likeRepository := game.NewLikeRepo(database)
	likeService := game.NewLikeService(likeRepository, gameRepository, cache, likeMQ, popularityMQ)
	likeHandler := game.NewLikeHandler(likeService)

	likeGroup := r.Group("/like")
	protectedLikeGroup := likeGroup.Group("")
	protectedLikeGroup.Use(jwt.JWTAuth(accountRepository, cache))
	protectedLikeGroup.POST("/like", likeLimiter, likeHandler.Like)
	protectedLikeGroup.POST("/unlike", likeLimiter, likeHandler.Unlike)
	protectedLikeGroup.GET("/isLiked", likeHandler.IsLiked)
	protectedLikeGroup.POST("/listMyLikedGames", likeHandler.ListMyLikedGames)

	commentRepository := game.NewCommentRepo(database)
	commentService := game.NewCommentService(commentRepository, gameRepository, cache, commentMQ, popularityMQ)
	commentHandler := game.NewCommentHandler(commentService, accountService)

	commentGroup := r.Group("/comment")
	commentGroup.POST("/listAll", commentHandler.GetAllComments)
	protectedCommentGroup := commentGroup.Group("")
	protectedCommentGroup.Use(jwt.JWTAuth(accountRepository, cache))
	protectedCommentGroup.POST("/publish", commentLimiter, commentHandler.PublishComment)
	protectedCommentGroup.POST("/delete", commentLimiter, commentHandler.DeleteComment)

	socialRepository := social2.NewSocialRepo(database)
	socialService := social2.NewSocialService(socialRepository, accountRepository, socialMQ, cache)
	socialHandler := social2.NewSocialHandler(socialService)

	accountGroup.POST("/getProfile", func(c *gin.Context) {
		var req account.GetProfileRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "invalid JSON request"})
			return
		}
		if req.AccountID == 0 {
			c.JSON(400, gin.H{"error": "account_id is required"})
			return
		}

		acc, err := accountService.FindByID(c.Request.Context(), req.AccountID)
		if err != nil {
			log.Printf("get profile: %v", err)
			c.JSON(500, gin.H{"error": "failed to load profile"})
			return
		}

		gameCount, _ := gameRepository.CountByAuthor(c.Request.Context(), req.AccountID)
		totalLikes, _ := gameRepository.TotalLikesByAuthor(c.Request.Context(), req.AccountID)
		followerCount, _ := socialRepository.CountFollowers(c.Request.Context(), req.AccountID)
		creatorCount, _ := socialRepository.CountCreators(c.Request.Context(), req.AccountID)

		c.JSON(200, account.GetProfileResponse{
			Account: account.FindByIDResponse{
				ID:        acc.ID,
				Username:  acc.Username,
				AvatarURL: acc.AvatarURL,
				Bio:       acc.Bio,
			},
			GameCount:     gameCount,
			TotalLikes:    totalLikes,
			FollowerCount: followerCount,
			CreatorCount:  creatorCount,
		})
	})

	socialGroup := r.Group("/social")
	protectedSocialGroup := socialGroup.Group("")
	protectedSocialGroup.Use(jwt.JWTAuth(accountRepository, cache))
	protectedSocialGroup.POST("/follow", socialLimiter, socialHandler.Follow)
	protectedSocialGroup.POST("/unfollow", socialLimiter, socialHandler.Unfollow)
	protectedSocialGroup.POST("/getAllFollowers", socialHandler.GetAllFollowers)
	protectedSocialGroup.POST("/getAllCreators", socialHandler.GetAllCreators)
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

	messageRepo := message.NewRepository(database)
	messageService := message.NewService(messageRepo)
	messageHandler := message.NewHandler(messageService)
	messageGroup := r.Group("/message")
	protectedMessageGroup := messageGroup.Group("")
	protectedMessageGroup.Use(jwt.JWTAuth(accountRepository, cache))
	protectedMessageGroup.POST("/send", messageHandler.Send)
	protectedMessageGroup.POST("/list", messageHandler.List)

	// 通知队列：复用三个业务交换机，只订阅"会产生通知"的路由键,真正的作用是新增队列和绑定
	if rmq != nil {
		if notifCh, err := rmq.NewChannel(); err == nil {
			if err := rabbitmq.DeclareTopic(notifCh, "like.events", "notification.like", "like.like"); err != nil {
				log.Printf("notification like topic init failed: %v", err)
			}
			if err := rabbitmq.DeclareTopic(notifCh, "comment.events", "notification.comment", "comment.publish"); err != nil {
				log.Printf("notification comment topic init failed: %v", err)
			}
			if err := rabbitmq.DeclareTopic(notifCh, "social.events", "notification.social", "social.follow"); err != nil {
				log.Printf("notification social topic init failed: %v", err)
			}
			notifCh.Close()
		} else {
			log.Printf("notification topology channel init failed: %v", err)
		}
	}

	sseHub := worker.NewSSEHub(database)
	notifGroup := r.Group("/notification")
	notifGroup.Use(sseHub.SSERequireAuth())
	sseHub.RegisterRoutes(r, notifGroup)

	go func() {
		if rmq == nil {
			log.Printf("Notification workers disabled (MQ not available)")
			return
		}

		hub := sseHub
		ctx := context.Background()
		for _, q := range []string{"notification.like", "notification.comment", "notification.social"} {
			go func(queue string) {
				for {
					ch, err := rmq.NewChannel()
					if err != nil {
						log.Printf("notification-%s: 创建 Channel 失败: %v, 5秒后重试", queue, err)
						time.Sleep(5 * time.Second)
						continue
					}
					w := worker.NewNotificationWorker(ch, database, queue, hub)
					if err := w.Run(ctx); err != nil {
						log.Printf("notification-%s: %v, 5秒后重连...", queue, err)
					}
					ch.Close()
					time.Sleep(5 * time.Second)
				}
			}(q)
		}
	}()

	return r
}
