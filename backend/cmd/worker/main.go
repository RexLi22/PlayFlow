package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"playflow/internal/config"
	"playflow/internal/db"
	"playflow/internal/game"
	"playflow/internal/middleware/rabbitmq"
	"playflow/internal/middleware/redis"
	"playflow/internal/observability"
	"playflow/internal/social"
	"playflow/internal/storage"
	"playflow/internal/worker"
	"strconv"
	"syscall"
	"time"

	"github.com/joho/godotenv"
	amqp "github.com/rabbitmq/amqp091-go"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if err := godotenv.Load(".env"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("load .env: %w", err)
	}

	configPath := os.Getenv("CONFIG_PATH")
	if configPath == "" {
		configPath = "configs/config.yaml"
	}
	log.Printf("worker loading config from %s", configPath)
	cfg, err := config.LoadConfig(configPath)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	database, err := db.NewDB(cfg.Database)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := db.CloseDB(database); closeErr != nil {
			log.Printf("failed to close database: %v", closeErr)
		}
	}()
	log.Printf(
		"worker MySQL connected: %s:%d/%s",
		cfg.Database.Host,
		cfg.Database.Port,
		cfg.Database.DBName,
	)

	var cache *redis.Client
	if cfg.Redis.Enabled {
		cache = redis.NewFromConfig(cfg.Redis)
		pingCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		pingErr := cache.Pong(pingCtx)
		cancel()

		if pingErr != nil {
			if closeErr := cache.Close(); closeErr != nil {
				log.Printf("close unavailable Redis client: %v", closeErr)
			}
			log.Printf("Redis unavailable; popularity worker disabled: %v", pingErr)
			cache = nil
		} else {
			defer func() {
				if closeErr := cache.Close(); closeErr != nil {
					log.Printf("failed to close Redis client: %v", closeErr)
				}
			}()
			log.Printf(
				"worker Redis connected: %s:%d/%d",
				cfg.Redis.Host,
				cfg.Redis.Port,
				cfg.Redis.DB,
			)
		}
	} else {
		log.Println("Redis disabled by config; popularity worker disabled")
	}

	url := "amqp://" + cfg.RabbitMQ.Username + ":" + cfg.RabbitMQ.Password +
		"@" + cfg.RabbitMQ.Host + ":" + strconv.Itoa(cfg.RabbitMQ.Port) + "/"
	conn, err := amqp.Dial(url)
	if err != nil {
		return fmt.Errorf("dial rabbitmq: %w", err)
	}
	defer func() {
		if closeErr := conn.Close(); closeErr != nil {
			log.Printf("failed to close RabbitMQ connection: %v", closeErr)
		}
	}()
	log.Printf(
		"worker RabbitMQ connected: %s:%d",
		cfg.RabbitMQ.Host,
		cfg.RabbitMQ.Port,
	)

	if err := declareTopology(conn, cache != nil); err != nil {
		return fmt.Errorf("declare topology: %w", err)
	}

	likeRepo := game.NewLikeRepo(database)
	gameRepo := game.NewGameRepo(database)
	commentRepo := game.NewCommentRepo(database)
	socialRepo := social.NewSocialRepo(database)
	likeService := game.NewLikeService(likeRepo, gameRepo, cache, nil, nil)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	pprofServer, err := observability.NewPprofServer(
		"Worker",
		cfg.ObservabilityConfig.Pprof.Enabled,
		cfg.ObservabilityConfig.Pprof.WorkerAddr,
	)
	if err != nil {
		log.Printf("Failed to start worker pprof server: %v", err)
	}
	if pprofServer != nil {
		defer func() {
			if closeErr := pprofServer.Close(); closeErr != nil {
				log.Printf("close worker pprof server: %v", closeErr)
			}
		}()
	}
	defer stop()

	store, err := storage.New()
	if err != nil {
		return err
	}
	packages := &game.Packages{DB: database, Store: store}
	go runWorkerWithRetry(ctx, "LaunchWorker", conn, func(ch *amqp.Channel) error { return worker.RunLaunches(ctx, ch, database, cache) })
	go runWorkerWithRetry(ctx, "PackageWorker", conn, func(ch *amqp.Channel) error { return worker.RunPackages(ctx, ch, packages) })
	go runWorkerWithRetry(ctx, "LikeWorker", conn, func(ch *amqp.Channel) error {
		return worker.NewLikeWorker(ch, likeService, rabbitmq.LikeQueueName).Run(ctx)
	})
	go runWorkerWithRetry(ctx, "CommentWorker", conn, func(ch *amqp.Channel) error {
		return worker.NewCommentWorker(ch, commentRepo, gameRepo, rabbitmq.CommentQueueName).Run(ctx)
	})
	go runWorkerWithRetry(ctx, "SocialWorker", conn, func(ch *amqp.Channel) error {
		return worker.NewSocialWorker(ch, socialRepo, cache, gameRepo, rabbitmq.SocialQueueName, cfg.Feed.FanoutThreshold).Run(ctx)
	})
	if cache != nil {
		go runWorkerWithRetry(ctx, "PopularityWorker", conn, func(ch *amqp.Channel) error {
			return worker.NewPopularityWorker(ch, cache, rabbitmq.PopularityQueueName).Run(ctx)
		})
		go runWorkerWithRetry(ctx, "FanoutWorker", conn, func(ch *amqp.Channel) error {
			return worker.NewFanoutWorker(
				ch,
				cache,
				gameRepo,
				socialRepo,
				rabbitmq.FanoutQueueName,
				cfg.Feed.FanoutThreshold,
			).Run(ctx)
		})
	} else {
		log.Printf("Redis disabled; fanout worker disabled")
	}

	<-ctx.Done()
	log.Printf("worker shutting down...")
	time.Sleep(2 * time.Second)
	log.Printf("worker stopped")
	return nil
}

// runWorkerWithRetry 为每个 Worker 创建独立 Channel，断开后自动重连。
func runWorkerWithRetry(
	ctx context.Context,
	name string,
	conn *amqp.Connection,
	fn func(*amqp.Channel) error,
) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		ch, err := conn.Channel()
		if err != nil {
			log.Printf("%s: create channel failed: %v, retry in 5s", name, err)
			time.Sleep(5 * time.Second)
			continue
		}

		if err := ch.Qos(50, 0, false); err != nil {
			log.Printf("%s: set qos failed: %v", name, err)
		}

		log.Printf("%s started, consuming", name)
		if err := fn(ch); err != nil {
			if ctx.Err() != nil {
				if closeErr := ch.Close(); closeErr != nil {
					log.Printf("%s: close channel failed: %v", name, closeErr)
				}
				return
			}
			log.Printf("%s: %v, retry in 5s", name, err)
		}

		if closeErr := ch.Close(); closeErr != nil {
			log.Printf("%s: close channel failed: %v", name, closeErr)
		}
		time.Sleep(5 * time.Second)
	}
}

func declareTopology(conn *amqp.Connection, withRedis bool) error {
	ch, err := conn.Channel()
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := ch.Close(); closeErr != nil {
			log.Printf("close topology channel: %v", closeErr)
		}
	}()

	topics := []struct {
		exchange string
		queue    string
		binding  string
	}{
		{rabbitmq.JobsExchange, rabbitmq.LaunchQueue, rabbitmq.LaunchRoute},
		{rabbitmq.JobsExchange, rabbitmq.PackageQueue, rabbitmq.PackageRoute},
		{"like.events", rabbitmq.LikeQueueName, "like.*"},
		{"comment.events", rabbitmq.CommentQueueName, "comment.*"},
		{"social.events", rabbitmq.SocialQueueName, "social.*"},
	}
	if withRedis {
		topics = append(topics,
			struct {
				exchange string
				queue    string
				binding  string
			}{"game.popularity.events", rabbitmq.PopularityQueueName, "game.popularity.*"},
			struct {
				exchange string
				queue    string
				binding  string
			}{"game.timeline.events", rabbitmq.FanoutQueueName, "game.timeline.publish"},
		)
	}

	for _, topic := range topics {
		if err := rabbitmq.DeclareTopic(ch, topic.exchange, topic.queue, topic.binding); err != nil {
			return fmt.Errorf("declare %s: %w", topic.queue, err)
		}
	}
	return nil
}
