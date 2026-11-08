package worker

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"feed-video/internal/middleware/rabbitmq"
	redis2 "feed-video/internal/middleware/redis"
	"feed-video/internal/video"
)

// PopularityWorker 消费热度事件，更新 Redis 分钟窗口 ZSET 并失效实体缓存。
type PopularityWorker struct {
	ch    *amqp.Channel
	cache *redis2.Client
	queue string
}

func NewPopularityWorker(ch *amqp.Channel, cache *redis2.Client, queue string) *PopularityWorker {
	return &PopularityWorker{ch: ch, cache: cache, queue: queue}
}

func (w *PopularityWorker) Run(ctx context.Context) error {
	if w == nil || w.ch == nil || w.cache == nil {
		return errors.New("popularity worker is not initialized")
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

func (w *PopularityWorker) handleDelivery(ctx context.Context, d amqp.Delivery) {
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
				log.Printf("popularity worker: 重试 %d 次后仍失败, 丢弃: %v", maxRetries, err)
				_ = d.Ack(false)
				return
			}
			wait := time.Duration(1<<uint(i)) * time.Second
			log.Printf("popularity worker: 处理失败, %v 后重试 (%d/%d): %v", wait, i+1, maxRetries, err)
			time.Sleep(wait)
			continue
		}
		_ = d.Ack(false)
		return
	}
}

func (w *PopularityWorker) process(ctx context.Context, body []byte) error {
	var event rabbitmq.PopularityEvent
	if err := json.Unmarshal(body, &event); err != nil {
		// 解析事件失败，直接丢弃
		return nil
	}
	if event.VideoID == 0 || event.Change == 0 {
		return nil
	}

	video.UpdatePopularityCache(ctx, w.cache, event.VideoID, event.Change)
	return nil
}
