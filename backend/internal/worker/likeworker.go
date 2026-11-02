package worker

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"feed-video/internal/middleware/rabbitmq"
	"feed-video/internal/video"
)

// StartLikeConsumer 消费点赞/取消事件，把关系与计数落到 MySQL。
func StartLikeConsumer(
	rmq *rabbitmq.Client,
	likeService *video.LikeService,
	queueName string,
) {
	if rmq == nil || likeService == nil {
		log.Printf("Like consumer disabled: rabbitmq or like service is not initialized")
		return
	}

	go func() {
		for {
			ch, err := rmq.NewChannel()
			if err != nil {
				log.Printf("like consumer: create channel failed: %v, retry in 5s", err)
				time.Sleep(5 * time.Second)
				continue
			}

			if err := ch.Qos(10, 0, false); err != nil {
				log.Printf("like consumer: set qos failed: %v", err)
			}

			deliveries, err := ch.Consume(queueName, "", false, false, false, false, nil)
			if err != nil {
				log.Printf("like consumer: register consume failed: %v, retry in 5s", err)
				if closeErr := ch.Close(); closeErr != nil {
					log.Printf("like consumer: close channel failed: %v", closeErr)
				}
				time.Sleep(5 * time.Second)
				continue
			}

			log.Printf("like consumer ready: queue=%s", queueName)

			for delivery := range deliveries {
				var event rabbitmq.LikeEvent
				if err := json.Unmarshal(delivery.Body, &event); err != nil {
					log.Printf("like consumer: decode event failed: %v", err)
					delivery.Ack(false) // 坏消息丢弃，避免无限重投
					continue
				}

				ctx, cancel := context.WithTimeout(context.Background(), time.Second)

				var applyErr error
				switch event.Action {
				case "like":
					applyErr = likeService.ApplyLike(ctx, event.UserID, event.VideoID)
				case "unlike":
					applyErr = likeService.ApplyUnlike(ctx, event.UserID, event.VideoID)
				default:
					log.Printf("like consumer: unknown action %q, drop", event.Action)
				}

				if applyErr != nil {
					log.Printf(
						"like consumer: apply failed: action=%s user_id=%d video_id=%d err=%v",
						event.Action, event.UserID, event.VideoID, applyErr,
					)
					delivery.Nack(false, true) // 重新入队，稍后重试
					cancel()
					continue
				}

				delivery.Ack(false)
				cancel()
			}

			if closeErr := ch.Close(); closeErr != nil {
				log.Printf("like consumer: close channel failed: %v", closeErr)
			}
			log.Printf("like consumer: channel closed, retry in 5s")
			time.Sleep(5 * time.Second)
		}
	}()
}
