package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"playflow/internal/auth"
	config2 "playflow/internal/config"
	"playflow/internal/db"
	"playflow/internal/http"
	"playflow/internal/middleware/rabbitmq"
	"playflow/internal/middleware/redis"
	"playflow/internal/observability"
	"playflow/internal/storage"
	"playflow/internal/worker"
	"strconv"
	"time"

	"github.com/joho/godotenv"
)

func main() {
	err := run()
	if err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if err := godotenv.Load(".env"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("load .env: %w", err)
	}
	if err := auth.ValidateConfig(); err != nil {
		return err
	}
	configPath := os.Getenv("CONFIG_PATH")
	if configPath == "" {
		configPath = "configs/config.yaml"
	}
	//log.Fatalf 会打印日志并直接退出进程，跳过 defer,所以替换成了别的
	log.Printf("loading config from %s", configPath)
	config, err := config2.LoadConfig(configPath)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}
	port := config.Server.Port

	database, err := db.NewDB(config.Database)
	if err != nil {
		return err
	}
	defer func() {
		err = db.CloseDB(database)
		if err != nil {
			log.Printf("failed to close database: %v", err)
		}
	}()
	if err := db.ConfigureAPIPool(database); err != nil {
		return fmt.Errorf("配置 API 的 MySQL 连接池失败: %w", err)
	}

	log.Printf(
		"MySQL connected: %s:%d/%s",
		config.Database.Host,
		config.Database.Port,
		config.Database.DBName,
	)

	if err := db.AutoMigrate(database); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}

	var cache *redis.Client
	if config.Redis.Enabled {
		cache = redis.NewFromConfig(config.Redis)
		//创建一次启动检查使用的 Context
		pingCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		pingErr := cache.Pong(pingCtx)
		cancel()

		if pingErr != nil {
			if closeErr := cache.Close(); closeErr != nil {
				log.Printf("close unavailable Redis client: %v", closeErr)
			}
			log.Printf("Redis unavailable; continuing without cache: %v", pingErr)
			cache = nil
		} else {
			defer func() {
				if closeErr := cache.Close(); closeErr != nil {
					log.Printf("close Redis client: %v", closeErr)
				}
			}()
			log.Printf(
				"Redis connected: %s:%d/%d",
				config.Redis.Host,
				config.Redis.Port,
				config.Redis.DB,
			)
		}
	} else {
		log.Println("Redis disabled by config")
	}

	// 连接 RabbitMQ（可选，用于消息队列）
	rmq, err := rabbitmq.NewFromConfig(config.RabbitMQ)
	if err != nil {
		log.Printf("RabbitMQ unavailable; continuing without messaging: %v", err)
	} else {
		defer func() {
			if closeErr := rmq.Close(); closeErr != nil {
				log.Printf("close RabbitMQ client: %v", closeErr)
			}
		}()
		log.Printf(
			"RabbitMQ connected: %s:%d",
			config.RabbitMQ.Host,
			config.RabbitMQ.Port,
		)
	}

	var tmq *rabbitmq.TimelineMQ
	if rmq != nil {
		tmq, err = rabbitmq.NewTimelineMQ(rmq)
		if err != nil {
			log.Printf("Timeline MQ init failed; outbox poller disabled: %v", err)
			tmq = nil
		} else {
			defer func() {
				if closeErr := tmq.Close(); closeErr != nil {
					log.Printf("close timeline mq: %v", closeErr)
				}
			}()
			log.Printf("Timeline MQ ready")
		}
	}

	var likeMQ *rabbitmq.LikeMQ
	if rmq != nil {
		var mqErr error
		likeMQ, mqErr = rabbitmq.NewLikeMQ(rmq)
		if mqErr != nil {
			log.Printf("Like MQ init failed; like falls back to synchronous writes: %v", mqErr)
			likeMQ = nil
		} else {
			defer func() {
				if closeErr := likeMQ.Close(); closeErr != nil {
					log.Printf("close like mq: %v", closeErr)
				}
			}()
			log.Printf("Like MQ ready")
		}
	}

	var commentMQ *rabbitmq.CommentMQ
	if rmq != nil {
		var mqErr error
		commentMQ, mqErr = rabbitmq.NewCommentMQ(rmq)
		if mqErr != nil {
			log.Printf("Comment MQ init failed; comments falls back to synchronous writes: %v", mqErr)
			commentMQ = nil
		} else {
			defer func() {
				if closeErr := commentMQ.Close(); closeErr != nil {
					log.Printf("close comment mq: %v", closeErr)
				}
			}()
			log.Printf("Comment MQ ready")
		}
	}

	var socialMQ *rabbitmq.SocialMQ
	if rmq != nil {
		var mqErr error
		socialMQ, mqErr = rabbitmq.NewSocialMQ(rmq)
		if mqErr != nil {
			log.Printf("Social MQ init failed; follow notifications will be skipped: %v", mqErr)
			socialMQ = nil
		} else {
			defer func() {
				if closeErr := socialMQ.Close(); closeErr != nil {
					log.Printf("close social mq: %v", closeErr)
				}
			}()
			log.Printf("Social MQ ready")
		}
	}

	var popularityMQ *rabbitmq.PopularityMQ
	if rmq != nil {
		var mqErr error
		popularityMQ, mqErr = rabbitmq.NewPopularityMQ(rmq)
		if mqErr != nil {
			log.Printf("Popularity MQ init failed; popularity events will be skipped: %v", mqErr)
			popularityMQ = nil
		} else {
			defer func() {
				if closeErr := popularityMQ.Close(); closeErr != nil {
					log.Printf("close popularity mq: %v", closeErr)
				}
			}()
			log.Printf("Popularity MQ ready")
		}
	}

	worker.StartOutboxPoller(database, tmq)
	worker.StartTimelineConsumer(cache, rmq, "game.timeline.update.queue")

	pprofServer, err := observability.NewPprofServer(
		"API",
		config.ObservabilityConfig.Pprof.Enabled,
		config.ObservabilityConfig.Pprof.ApiAddr,
	)
	if err != nil {
		log.Printf("Failed to start API pprof server: %v", err)
	}
	if pprofServer != nil {
		defer func() {
			if closeErr := pprofServer.Close(); closeErr != nil {
				log.Printf("close API pprof server: %v", closeErr)
			}
		}()
	}

	store, err := storage.New()
	if err != nil {
		return err
	}
	initCtx, stop := context.WithTimeout(context.Background(), 15*time.Second)
	defer stop()
	if err := store.Init(initCtx); err != nil {
		return fmt.Errorf("initialize game storage: %w", err)
	}
	r := http.SetRouter(database, store, cache, rmq, likeMQ, commentMQ, socialMQ, popularityMQ)
	log.Printf("API starting on :%d", port)
	//strconv.Itoa将整数（Integer）转换成字符串（String）
	addr := ":" + strconv.Itoa(port)
	err = r.Run(addr)

	if err != nil {
		return fmt.Errorf("failed to run API: %w", err)
	}
	return nil

}
