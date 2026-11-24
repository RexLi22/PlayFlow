package main

import (
	"context"
	"errors"
	"feed-video/internal/config"
	"feed-video/internal/db"
	"feed-video/internal/feed"
	"feed-video/internal/middleware/redis"
	"feed-video/internal/social"
	"feed-video/internal/video"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/joho/godotenv"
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
	cfg, err := config.LoadConfig(configPath)
	if err != nil {
		return err
	}

	database, err := db.NewDB(cfg.Database)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := db.CloseDB(database); closeErr != nil {
			log.Printf("close database: %v", closeErr)
		}
	}()

	if !cfg.Redis.Enabled {
		return errors.New("redis must be enabled for feed backfill")
	}

	cache := redis.NewFromConfig(cfg.Redis)
	pingCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	pingErr := cache.Pong(pingCtx)
	cancel()
	if pingErr != nil {
		_ = cache.Close()
		return fmt.Errorf("redis unavailable: %w", pingErr)
	}
	defer func() {
		if closeErr := cache.Close(); closeErr != nil {
			log.Printf("close redis: %v", closeErr)
		}
	}()

	ctx := context.Background()
	videoRepo := video.NewVideoRepo(database)
	socialRepo := social.NewSocialRepo(database)

	if err := backfillOutboxes(ctx, videoRepo, cache); err != nil {
		return err
	}
	if err := backfillFollowingSets(ctx, socialRepo, cache); err != nil {
		return err
	}
	return nil
}

func backfillOutboxes(ctx context.Context, videoRepo *video.VideoRepo, cache *redis.Client) error {
	authorIDs, err := videoRepo.ListAuthorIDs(ctx)
	if err != nil {
		return err
	}
	log.Printf("backfill outbox: %d authors", len(authorIDs))

	for i, authorID := range authorIDs {
		videos, err := videoRepo.ListRecentByAuthor(ctx, authorID, feed.OutboxKeepCount)
		if err != nil {
			return err
		}

		outboxKey := feed.OutboxKey(cache, authorID)
		entries := make([]redis.ZAddEntry, 0, len(videos))
		for _, v := range videos {
			entries = append(entries, redis.ZAddEntry{
				Key:    outboxKey,
				Score:  float64(v.CreateTime.Unix()),
				Member: feed.ZSetMember(v.ID),
			})
		}
		if err := cache.ZAddMany(ctx, entries, feed.OutboxKeepCount); err != nil {
			return err
		}

		if (i+1)%100 == 0 {
			log.Printf("backfill outbox: %d/%d", i+1, len(authorIDs))
		}
	}
	return nil
}

func backfillFollowingSets(ctx context.Context, socialRepo *social.SocialRepo, cache *redis.Client) error {
	followerIDs, err := socialRepo.ListFollowerAccountIDs(ctx)
	if err != nil {
		return err
	}
	log.Printf("backfill following: %d followers", len(followerIDs))

	for i, followerID := range followerIDs {
		ids, err := socialRepo.ListFollowingIDs(ctx, followerID)
		if err != nil {
			return err
		}
		if err := cache.SAdd(ctx, social.FollowingKey(cache, followerID), ids...); err != nil {
			return err
		}

		if (i+1)%100 == 0 {
			log.Printf("backfill following: %d/%d", i+1, len(followerIDs))
		}
	}
	return nil
}
