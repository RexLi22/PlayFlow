package worker

import (
	"context"
	"encoding/json"
	"errors"
	"feed-video/internal/account"
	"feed-video/internal/middleware/rabbitmq"
	"feed-video/internal/video"
	"log"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"gorm.io/gorm"
)

// NotificationHub 是通知落库后的推送出口；11.1 不接 SSE，传 nil。
type NotificationHub interface {
	Push(userID uint, n *video.Notification)
}

type NotificationWorker struct {
	ch    *amqp.Channel
	db    *gorm.DB
	queue string
	hub   NotificationHub
}

func NewNotificationWorker(ch *amqp.Channel, db *gorm.DB, queue string, hub NotificationHub) *NotificationWorker {
	return &NotificationWorker{ch: ch, db: db, queue: queue, hub: hub}
}

func (w *NotificationWorker) Run(ctx context.Context) error {
	if w == nil || w.ch == nil || w.db == nil {
		return errors.New("notification worker is not initialized")
	}
	if w.queue == "" {
		return errors.New("queue is required")
	}
	if err := w.db.WithContext(ctx).AutoMigrate(&video.Notification{}); err != nil {
		return err
	}

	deliveries, err := w.ch.Consume(
		w.queue,
		"",    // consumer tag：交给 broker 自动生成
		false, // autoAck=false：手动 Ack
		false, // exclusive
		false, // noLocal
		false, // noWait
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

func (w *NotificationWorker) handleDelivery(ctx context.Context, d amqp.Delivery) {
	const maxRetries = 3
	for i := 0; i <= maxRetries; i++ {
		select {
		case <-ctx.Done():
			_ = d.Nack(false, true)
			return
		default:
		}

		if err := w.process(ctx, d); err != nil {
			if i >= maxRetries {
				log.Printf("notification worker: 重试 %d 次后仍失败, 丢弃: %v", maxRetries, err)
				_ = d.Ack(false)
				return
			}
			wait := time.Duration(1<<uint(i)) * time.Second
			log.Printf("notification worker: 处理失败, %v 后重试 (%d/%d): %v", wait, i+1, maxRetries, err)
			time.Sleep(wait)
			continue
		}

		_ = d.Ack(false)
		return
	}
}

func (w *NotificationWorker) process(ctx context.Context, d amqp.Delivery) error {
	body := d.Body
	if len(body) == 0 {
		return nil
	}
	routingKey := d.RoutingKey

	var notif *video.Notification

	switch {
	case routingKey == "like.like":
		var evt rabbitmq.LikeEvent
		if err := json.Unmarshal(body, &evt); err != nil {
			return nil
		}
		if evt.UserID == 0 || evt.VideoID == 0 {
			return nil
		}

		var userName string
		if err := w.db.WithContext(ctx).Model(&account.Account{}).Where("id = ?", evt.UserID).Select("username").Scan(&userName).Error; err != nil {
			return err
		}

		var authorID uint
		if err := w.db.WithContext(ctx).Model(&struct {
			ID       uint
			AuthorID uint
		}{}).Table("videos").Where("id = ?", evt.VideoID).Select("author_id").Scan(&authorID).Error; err != nil {
			return err
		}
		if authorID == 0 || authorID == evt.UserID {
			return nil
		}

		notif = &video.Notification{
			RecipientID: authorID,
			SenderID:    evt.UserID,
			Type:        "like",
			TargetID:    evt.VideoID,
			Content:     userName + "点赞了你的视频"}
	case routingKey == "comment.publish":
		var evt rabbitmq.CommentEvent
		if err := json.Unmarshal(body, &evt); err != nil {
			return nil
		}
		if evt.AuthorID == 0 || evt.VideoID == 0 {
			return nil
		}

		var authorID uint
		if err := w.db.WithContext(ctx).Model(&struct {
			ID       uint
			AuthorID uint
		}{}).Table("videos").Where("id = ?", evt.VideoID).Select("author_id").Scan(&authorID).Error; err != nil {
			return err
		}
		if authorID == 0 || authorID == evt.AuthorID {
			return nil
		}
		notif = &video.Notification{
			RecipientID: authorID,
			SenderID:    evt.AuthorID,
			Type:        "comment",
			TargetID:    evt.VideoID,
			Content:     evt.Username + "评论了你的视频"}
	case routingKey == "social.follow":
		var evt rabbitmq.SocialEvent
		if err := json.Unmarshal(body, &evt); err != nil {
			return nil
		}
		if evt.FollowerID == 0 || evt.VloggerID == 0 {
			return nil
		}

		var userName string
		if err := w.db.WithContext(ctx).Model(&account.Account{}).Where("id = ?", evt.FollowerID).Select("username").Scan(&userName).Error; err != nil {
			return err
		}

		notif = &video.Notification{
			RecipientID: evt.VloggerID,
			SenderID:    evt.FollowerID,
			Type:        "follow",
			TargetID:    evt.FollowerID,
			Content:     userName + "关注了你"}
	}

	if notif == nil {
		return nil
	}
	if err := w.db.WithContext(ctx).Create(notif).Error; err != nil {
		return err
	}
	if w.hub != nil {
		w.hub.Push(notif.RecipientID, notif)
	}
	return nil
}
