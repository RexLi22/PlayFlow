package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	redis2 "playflow/internal/middleware/redis"
	"time"

	"playflow/internal/game"
	"playflow/internal/middleware/rabbitmq"

	"gorm.io/gorm"
)

const (
	outboxPollInterval = time.Second
	outboxBatchSize    = 100
	timelineKeepCount  = 1000
)

// StartOutboxPoller 持续把 outbox_msgs 里 pending 的事件投递到 MQ，成功后标记 published。
func StartOutboxPoller(db *gorm.DB, tmq *rabbitmq.TimelineMQ) {
	if db == nil || tmq == nil {
		log.Printf("Outbox poller disabled: database or timeline mq is not initialized")
		return
	}

	go func() {
		for {
			var messages []game.OutboxMsg

			err := db.Where("status = ?", game.OutboxStatusPending).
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
				var err error
				switch msg.EventType {
				case game.EventTypeGamePublished:
					err = tmq.PublishGame(context.Background(), msg.GameID, msg.CreateTime)
				case game.EventLaunch:
					err = tmq.PublishConfirmed(context.Background(), rabbitmq.JobsExchange, rabbitmq.LaunchRoute, msg)
				case game.EventPackageUploaded, game.EventVersionRetired:
					err = tmq.PublishConfirmed(context.Background(), rabbitmq.JobsExchange, rabbitmq.PackageRoute, msg)
				default:
					err = fmt.Errorf("unknown outbox type %q", msg.EventType)
				}
				if err != nil {
					time.Sleep(outboxPollInterval)
					log.Printf(
						"publish outbox message failed: id=%d game_id=%d err=%v",
						msg.ID,
						msg.GameID,
						err,
					)
					continue
				}

				if err := db.Model(&game.OutboxMsg{}).
					Where("id = ? AND status = ?", msg.ID, game.OutboxStatusPending).
					Update("status", game.OutboxStatusPublished).Error; err != nil {
					log.Printf("mark outbox message published failed: id=%d err=%v", msg.ID, err)
				}
			}
		}
	}()
}

// StartTimelineConsumer 消费时间线事件，把 game_id 写进 Redis 有序集合。
func StartTimelineConsumer(
	cache *redis2.Client,
	rmq *rabbitmq.Client,
	queueName string,
) {
	if cache == nil || rmq == nil {
		log.Printf("Timeline consumer disabled: redis or rabbitmq is not initialized")
		return
	}

	go func() {
		for {
			// 消费者用独立 channel，不与发布器共用
			ch, err := rmq.NewChannel()
			if err != nil {
				log.Printf("timeline consumer: create channel failed: %v, retry in 5s", err)
				time.Sleep(5 * time.Second)
				continue
			}

			// 设置 QoS（预取限流）,未确认消息最多 10 条，防止一次拉太多
			//prefetchCount=10预取消息数量上限,prefetchSize=0预取消息大小上限（字节）0表示无大小限制,global=false预取限制的作用范围
			if err := ch.Qos(10, 0, false); err != nil {
				log.Printf("timeline consumer: set qos failed: %v", err)
			}

			deliveries, err := ch.Consume(
				queueName,
				"",
				false, // autoAck=false：处理完手动 Ack
				false, // exclusive
				false, // noLocal
				false, // noWait
				nil,
			)
			if err != nil {
				log.Printf("timeline consumer: register consume failed: %v, retry in 5s", err)
				if closeErr := ch.Close(); closeErr != nil {
					log.Printf("timeline consumer: close channel failed: %v", closeErr)
				}
				time.Sleep(5 * time.Second)
				continue
			}

			log.Printf("timeline consumer ready: queue=%s", queueName)

			for delivery := range deliveries {
				var event rabbitmq.TimelineEvent
				if err := json.Unmarshal(delivery.Body, &event); err != nil {
					log.Printf("timeline consumer: decode event failed: %v", err)
					delivery.Ack(false) // 坏消息直接丢弃，避免无限重投
					continue
				}

				ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
				key := cache.Key("feed:global_timeline")

				if err := cache.ZAdd(
					ctx,
					key,
					float64(event.CreateTime),
					fmt.Sprintf("%020d", event.GameID),
				); err != nil {
					log.Printf(
						"timeline consumer: zadd failed: game_id=%d err=%v",
						event.GameID,
						err,
					)
					delivery.Nack(false, true) // 重新入队，稍后再投
					cancel()
					continue
				}

				if err := cache.ZRemRangeByRank(ctx, key, 0, -timelineKeepCount-1); err != nil {
					log.Printf("timeline consumer: trim timeline failed: %v", err)
				}

				delivery.Ack(false)
				cancel()
			}

			// deliveries 关闭说明 channel 断了，关掉后重连
			if closeErr := ch.Close(); closeErr != nil {
				log.Printf("timeline consumer: close channel failed: %v", closeErr)
			}
			log.Printf("timeline consumer: channel closed, retry in 5s")
			time.Sleep(5 * time.Second)
		}
	}()
}
