package worker

import (
	"context"
	"log"
	"time"

	"feed-video/internal/middleware/rabbitmq"
	"feed-video/internal/video"

	"gorm.io/gorm"
)

const (
	outboxPollInterval = time.Second
	outboxBatchSize    = 100
)

// StartOutboxPoller 持续把 outbox_msgs 里 pending 的事件投递到 MQ，成功后标记 published。
func StartOutboxPoller(db *gorm.DB, tmq *rabbitmq.TimelineMQ) {
	if db == nil || tmq == nil {
		log.Printf("Outbox poller disabled: database or timeline mq is not initialized")
		return
	}

	go func() {
		for {
			var messages []video.OutboxMsg

			err := db.Where("status = ?", video.OutboxStatusPending).
				Order("id ASC").
				Limit(outboxBatchSize).
				Find(&messages).Error
			if err != nil {
				log.Printf("load pending outbox messages: %v", err)
				time.Sleep(outboxPollInterval)
				continue
			}
			if len(messages) == 0 {
				time.Sleep(outboxPollInterval)
				continue
			}

			for _, msg := range messages {
				if err := tmq.PublishVideo(
					context.Background(), //返回一个空的 Context，这个 Context 永远不会被取消、没有截止时间、也不携带任何值
					msg.VideoID,
					msg.CreateTime,
				); err != nil {
					log.Printf(
						"publish outbox message failed: id=%d video_id=%d err=%v",
						msg.ID,
						msg.VideoID,
						err,
					)
					continue
				}

				if err := db.Model(&video.OutboxMsg{}).
					Where("id = ? AND status = ?", msg.ID, video.OutboxStatusPending).
					Update("status", video.OutboxStatusPublished).Error; err != nil {
					log.Printf("mark outbox message published failed: id=%d err=%v", msg.ID, err)
				}
			}
		}
	}()
}
