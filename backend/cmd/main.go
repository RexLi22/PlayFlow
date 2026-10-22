package main

import (
	"context"
	"errors"
	"feed-video/internal/auth"
	config2 "feed-video/internal/config"
	"feed-video/internal/db"
	"feed-video/internal/http"
	"feed-video/internal/middleware/redis"
	"fmt"
	"log"
	"os"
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

	r := http.SetRouter(database, cache)
	log.Printf("API starting on :%d", port)
	//strconv.Itoa将整数（Integer）转换成字符串（String）
	addr := ":" + strconv.Itoa(port)
	err = r.Run(addr)

	if err != nil {
		return fmt.Errorf("failed to run API: %w", err)
	}
	return nil

}
