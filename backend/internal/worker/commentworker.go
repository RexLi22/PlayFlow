package worker

import (
	"context"
	"encoding/json"
	"feed-video/internal/middleware/rabbitmq"
	"feed-video/internal/video"
	"log"
	"strings"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

const commentMaxRetries = 3

// StartCommentConsumer 消费评论事件，把评论落到 MySQL 并给视频热度 +1。
func StartCommentConsumer(
	rmq *rabbitmq.Client,
	commentRepo *video.CommentRepo,
	videoRepo *video.VideoRepo,
	queueName string,
) {
	if rmq == nil || commentRepo == nil || videoRepo == nil {
		log.Printf("Comment consumer disabled: rabbitmq or repositories are not initialized")
		return
	}

	go func() {
		for {
			ch, err := rmq.NewChannel()
			if err != nil {
				log.Printf("comment consumer: create channel failed: %v, retry in 5s", err)
				time.Sleep(5 * time.Second)
				continue
			}

			if err := ch.Qos(10, 0, false); err != nil {
				log.Printf("comment consumer: set qos failed: %v", err)
			}

			deliveries, err := ch.Consume(queueName, "", false, false, false, false, nil)
			if err != nil {
				log.Printf("comment consumer: register consume failed: %v, retry in 5s", err)
				if closeErr := ch.Close(); closeErr != nil {
					log.Printf("comment consumer: close channel failed: %v", closeErr)
				}
				time.Sleep(5 * time.Second)
				continue
			}

			log.Printf("comment consumer ready: queue=%s", queueName)

			for delivery := range deliveries {
				handleCommentDelivery(commentRepo, videoRepo, delivery)
			}

			if closeErr := ch.Close(); closeErr != nil {
				log.Printf("comment consumer: close channel failed: %v", closeErr)
			}

			log.Printf("comment consumer: channel closed, retry in 5s")
			time.Sleep(5 * time.Second)
		}
	}()
}

func handleCommentDelivery(
	commentRepo *video.CommentRepo,
	videoRepo *video.VideoRepo,
	delivery amqp.Delivery) {
	var event rabbitmq.CommentEvent
	if err := json.Unmarshal(delivery.Body, &event); err != nil {
		log.Printf("comment consumer: decode event failed: %v", err)
		delivery.Ack(false) // 坏消息丢弃，避免无限重投
		return
	}
	for i := 0; i <= commentMaxRetries; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		applyErr := applyCommentEvent(ctx, commentRepo, videoRepo, &event)
		cancel()

		if applyErr == nil {
			delivery.Ack(false)
			return
		}
		if i >= commentMaxRetries {
			log.Printf(
				"comment consumer: retry %d times failed, drop: event_id=%s err=%v",
				commentMaxRetries, event.EventID, applyErr,
			)
			delivery.Ack(false)
			return
		}

		wait := time.Duration(1<<uint(i)) * time.Second
		log.Printf(
			"comment consumer: apply failed, retry in %v (%d/%d): event_id=%s err=%v",
			wait, i+1, commentMaxRetries, event.EventID, applyErr,
		)
		time.Sleep(wait)
	}
}

func applyCommentEvent(
	ctx context.Context,
	commentRepo *video.CommentRepo,
	videoRepo *video.VideoRepo,
	event *rabbitmq.CommentEvent,
) error {
	switch event.Action {
	case "publish":
		return applyCommentPublish(ctx, commentRepo, videoRepo, event)
	case "delete":
		return applyCommentDelete(ctx, commentRepo, event)
	default:
		log.Printf("comment consumer: unknown action %q, drop", event.Action)
		return nil
	}
}

func applyCommentPublish(
	ctx context.Context,
	commentRepo *video.CommentRepo,
	videoRepo *video.VideoRepo,
	event *rabbitmq.CommentEvent,
) error {
	if event.VideoID == 0 || event.AuthorID == 0 || strings.TrimSpace(event.Content) == "" {
		return nil
	}

	exists, err := videoRepo.IsExist(ctx, event.VideoID)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}

	comment := &video.Comment{
		Username: strings.TrimSpace(event.Username),
		VideoID:  event.VideoID,
		AuthorID: event.AuthorID,
		Content:  strings.TrimSpace(event.Content),
	}
	if err := commentRepo.CreateComment(ctx, comment); err != nil {
		return err
	}
	return videoRepo.ChangePopularity(ctx, event.VideoID, 1)
}

func applyCommentDelete(
	ctx context.Context,
	commentRepo *video.CommentRepo,
	event *rabbitmq.CommentEvent,
) error {
	if event.CommentID == 0 {
		return nil
	}

	comment, err := commentRepo.GetByID(ctx, event.CommentID)
	if err != nil {
		return err
	}
	if comment == nil {
		return nil
	}

	return commentRepo.DeleteComment(ctx, comment)
}
