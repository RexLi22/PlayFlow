package worker

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"playflow/internal/feed"
	"playflow/internal/game"
	redis2 "playflow/internal/middleware/redis"
	"time"

	"github.com/go-sql-driver/mysql"
	amqp "github.com/rabbitmq/amqp091-go"

	"playflow/internal/middleware/rabbitmq"
	"playflow/internal/social"
)

// SocialWorker 消费关注/取关事件，把关系落到 MySQL。
type SocialWorker struct {
	ch        *amqp.Channel
	repo      *social.SocialRepo
	cache     *redis2.Client
	gameRepo  *game.GameRepo
	queue     string
	threshold int64
}

func NewSocialWorker(
	ch *amqp.Channel,
	repo *social.SocialRepo,
	cache *redis2.Client,
	gameRepo *game.GameRepo,
	queue string,
	threshold int64,
) *SocialWorker {
	return &SocialWorker{
		ch:        ch,
		repo:      repo,
		cache:     cache,
		gameRepo:  gameRepo,
		queue:     queue,
		threshold: threshold,
	}
}

func (w *SocialWorker) Run(ctx context.Context) error {
	if w == nil || w.ch == nil || w.repo == nil {
		return errors.New("social worker is not initialized")
	}
	if w.queue == "" {
		return errors.New("queue is required")
	}

	deliveries, err := w.ch.Consume(
		w.queue,
		"",
		false,
		false,
		false,
		false,
		nil,
	)
	if err != nil {
		return err
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case d, ok := <-deliveries:
			if !ok {
				return errors.New("deliveries channel closed")
			}
			w.handleDelivery(ctx, d)
		}
	}
}

func (w *SocialWorker) handleDelivery(ctx context.Context, d amqp.Delivery) {
	const maxRetries = 3
	for i := 0; i <= maxRetries; i++ {
		select {
		case <-ctx.Done():
			_ = d.Nack(false, true)
			return
		default:
		}
		if err := w.process(ctx, d.Body); err != nil {
			if i >= maxRetries {
				log.Printf("social worker: 重试 %d 次后仍失败, 丢弃: %v", maxRetries, err)
				_ = d.Ack(false)
				return
			}
			wait := time.Duration(1<<uint(i)) * time.Second
			log.Printf("social worker: 处理失败, %v 后重试 (%d/%d): %v", wait, i+1, maxRetries, err)
			time.Sleep(wait)
			continue
		}
		_ = d.Ack(false)
		return
	}
}

func (w *SocialWorker) process(ctx context.Context, body []byte) error {
	var event rabbitmq.SocialEvent
	if err := json.Unmarshal(body, &event); err != nil {
		// 解析事件失败，直接丢弃
		return nil
	}
	if event.FollowerID == 0 || event.CreatorID == 0 {
		return nil
	}

	switch event.Action {
	case "follow":
		err := w.repo.Follow(ctx, &social.Social{
			FollowerID: event.FollowerID,
			CreatorID:  event.CreatorID,
		})
		if err != nil {
			var mysqlErr *mysql.MySQLError
			if !errors.As(err, &mysqlErr) || mysqlErr.Number != 1062 {
				return err
			}
		}
		return w.backfillFollowingInbox(ctx, event.FollowerID, event.CreatorID)
	case "unfollow":
		return w.repo.Unfollow(ctx, &social.Social{
			FollowerID: event.FollowerID,
			CreatorID:  event.CreatorID,
		})
	default:
		log.Printf("social worker: unknown action %q, drop", event.Action)
		return nil
	}
}

func (w *SocialWorker) backfillFollowingInbox(ctx context.Context, followerID, creatorID uint) error {
	if w.cache == nil {
		return nil
	}

	count, err := w.repo.CountFollowers(ctx, creatorID)
	if err != nil {
		return err
	}
	if count >= w.threshold {
		log.Printf("social worker: creator=%d followers=%d >= threshold=%d, skip backfill",
			creatorID, count, w.threshold)
		return nil
	}

	entries, err := w.loadOutboxEntries(ctx, creatorID)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		// 历史游戏没有经过 Fanout 事件：从 MySQL 补，并顺手把作者发件箱建起来
		entries, err = w.loadAuthorGames(ctx, creatorID)
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			return nil
		}
		if err := w.cache.ZAddMany(ctx, entries, feed.OutboxKeepCount); err != nil {
			return err
		}
	}

	inboxKey := feed.InboxKey(w.cache, followerID)
	inboxEntries := make([]redis2.ZAddEntry, 0, len(entries))
	for _, entry := range entries {
		inboxEntries = append(inboxEntries, redis2.ZAddEntry{
			Key:    inboxKey,
			Score:  entry.Score,
			Member: entry.Member,
		})
	}
	return w.cache.ZAddMany(ctx, inboxEntries, feed.InboxKeepCount)
}

func (w *SocialWorker) loadOutboxEntries(ctx context.Context, creatorID uint) ([]redis2.ZAddEntry, error) {
	outboxKey := feed.OutboxKey(w.cache, creatorID)
	members, err := w.cache.ZRevRangeByScoreWithScores(
		ctx,
		outboxKey,
		"+inf",
		feed.OutboxKeepCount,
	)
	if err != nil {
		return nil, err
	}

	entries := make([]redis2.ZAddEntry, 0, len(members))
	for _, member := range members {
		entries = append(entries, redis2.ZAddEntry{
			Key:    outboxKey,
			Score:  member.Score,
			Member: member.Member,
		})
	}
	return entries, nil
}

func (w *SocialWorker) loadAuthorGames(ctx context.Context, creatorID uint) ([]redis2.ZAddEntry, error) {
	if w.gameRepo == nil {
		return nil, errors.New("social worker: game repo is not initialized")
	}

	games, err := w.gameRepo.ListRecentByAuthor(ctx, creatorID, feed.OutboxKeepCount)
	if err != nil {
		return nil, err
	}

	outboxKey := feed.OutboxKey(w.cache, creatorID)
	entries := make([]redis2.ZAddEntry, 0, len(games))
	for _, v := range games {
		entries = append(entries, redis2.ZAddEntry{
			Key:    outboxKey,
			Score:  float64(v.CreateTime.Unix()),
			Member: feed.ZSetMember(v.ID),
		})
	}
	return entries, nil
}
