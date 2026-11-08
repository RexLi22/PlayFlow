package worker

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"feed-video/internal/middleware/rabbitmq"
	"feed-video/internal/video"
)

// LikeWorker 消费点赞/取消点赞事件，把关系与计数落到 MySQL。
// 依赖保持项目的 LikeService（事务封装在 LikeRepo 里），只把形态改成原版的结构体 + Run。
type LikeWorker struct {
	ch      *amqp.Channel
	service *video.LikeService
	queue   string
}

func NewLikeWorker(ch *amqp.Channel, service *video.LikeService, queue string) *LikeWorker {
	return &LikeWorker{ch: ch, service: service, queue: queue}
}

func (w *LikeWorker) Run(ctx context.Context) error {
	if w == nil || w.ch == nil || w.service == nil {
		return errors.New("like worker is not initialized")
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

func (w *LikeWorker) handleDelivery(ctx context.Context, d amqp.Delivery) {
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
				log.Printf("like worker: 重试 %d 次后仍失败, 丢弃: %v", maxRetries, err)
				_ = d.Ack(false)
				return
			}
			wait := time.Duration(1<<uint(i)) * time.Second
			log.Printf("like worker: 处理失败, %v 后重试 (%d/%d): %v", wait, i+1, maxRetries, err)
			time.Sleep(wait)
			continue
		}
		_ = d.Ack(false)
		return
	}
}

func (w *LikeWorker) process(ctx context.Context, body []byte) error {
	var event rabbitmq.LikeEvent
	if err := json.Unmarshal(body, &event); err != nil {
		// 解析事件失败，直接丢弃
		return nil
	}
	if event.UserID == 0 || event.VideoID == 0 {
		return nil
	}

	switch event.Action {
	case "like":
		return w.service.ApplyLike(ctx, event.UserID, event.VideoID)
	case "unlike":
		return w.service.ApplyUnlike(ctx, event.UserID, event.VideoID)
	default:
		log.Printf("like worker: unknown action %q, drop", event.Action)
		return nil
	}
}
