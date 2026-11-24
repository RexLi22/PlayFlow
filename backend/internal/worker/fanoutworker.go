package worker

import (
	"context"
	"encoding/json"
	"errors"
	"feed-video/internal/feed"
	"feed-video/internal/middleware/rabbitmq"
	redis2 "feed-video/internal/middleware/redis"
	"feed-video/internal/social"
	"feed-video/internal/video"
	"log"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

const fanoutBatchSize = 500

type FanoutWorker struct {
	ch         *amqp.Channel
	cache      *redis2.Client
	videoRepo  *video.VideoRepo
	socialRepo *social.SocialRepo
	queue      string
	threshold  int64
}

func NewFanoutWorker(
	ch *amqp.Channel,
	cache *redis2.Client,
	videoRepo *video.VideoRepo,
	socialRepo *social.SocialRepo,
	queue string,
	threshold int64,
) *FanoutWorker {
	return &FanoutWorker{
		ch:         ch,
		cache:      cache,
		videoRepo:  videoRepo,
		socialRepo: socialRepo,
		queue:      queue,
		threshold:  threshold,
	}
}

func (w *FanoutWorker) Run(ctx context.Context) error {
	if w == nil || w.ch == nil || w.cache == nil ||
		w.videoRepo == nil || w.socialRepo == nil {
		return errors.New("fanout worker is not initialized")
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

func (w *FanoutWorker) handleDelivery(ctx context.Context, d amqp.Delivery) {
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
				log.Printf("fanout worker: 重试 %d 次后仍失败, 转入死信: %v", maxRetries, err)
				_ = d.Nack(false, false) // 不重投，交给 dlx.events
				return
			}
			wait := time.Duration(1<<uint(i)) * time.Second
			log.Printf("fanout worker: 处理失败, %v 后重试 (%d/%d): %v", wait, i+1, maxRetries, err)
			time.Sleep(wait)
			continue
		}

		_ = d.Ack(false)
		return
	}
}

func (w *FanoutWorker) process(ctx context.Context, body []byte) error {
	var event rabbitmq.TimelineEvent
	if err := json.Unmarshal(body, &event); err != nil {
		return nil // 毒消息直接丢弃
	}
	if event.VideoID == 0 {
		return nil
	}

	v, err := w.videoRepo.GetVideoByID(ctx, event.VideoID)
	if err != nil {
		if errors.Is(err, video.ErrVideoNotFound) {
			return nil
		}
		return err
	}

	score := float64(v.CreateTime.Unix()) // 关注流用秒级
	member := feed.ZSetMember(v.ID)

	// 1) 所有作者的视频都进自己的发件箱（大V的读侧靠它拉取）
	if err := w.cache.ZAddMany(ctx, []redis2.ZAddEntry{{
		Key:    feed.OutboxKey(w.cache, v.AuthorID),
		Score:  score,
		Member: member,
	}}, feed.OutboxKeepCount); err != nil {
		return err
	}

	// 2) 粉丝数决定是否写扩散
	count, err := w.socialRepo.CountFollowers(ctx, v.AuthorID)
	if err != nil {
		return err
	}
	if count >= w.threshold {
		log.Printf("fanout worker: author=%d followers=%d >= threshold=%d, skip fanout",
			v.AuthorID, count, w.threshold)
		return nil
	}

	followerIDs, err := w.socialRepo.ListFollowerIDs(ctx, v.AuthorID)
	if err != nil {
		return err
	}

	// 3) 分批 pipeline 写粉丝收件箱
	for start := 0; start < len(followerIDs); start += fanoutBatchSize {
		end := start + fanoutBatchSize
		if end > len(followerIDs) {
			end = len(followerIDs)
		}

		entries := make([]redis2.ZAddEntry, 0, end-start)
		for _, followerID := range followerIDs[start:end] {
			entries = append(entries, redis2.ZAddEntry{
				Key:    feed.InboxKey(w.cache, followerID),
				Score:  score,
				Member: member,
			})
		}
		if err := w.cache.ZAddMany(ctx, entries, feed.InboxKeepCount); err != nil {
			return err
		}
	}

	return nil
}
