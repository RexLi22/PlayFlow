package rabbitmq

import (
	"context"
	"errors"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	likeExchange   = "like.events"
	likeQueue      = "like.events.queue"
	likeBindingKey = "like.*"

	likeLikeRK   = "like.like"
	likeUnlikeRK = "like.unlike"
)

// LikeQueueName 供消费者声明要消费的队列名，避免 main 里写字面量。
const LikeQueueName = likeQueue

// LikeEvent 是一条"点赞/取消"事件。
type LikeEvent struct {
	EventID    string    `json:"event_id"`
	Action     string    `json:"action"`
	UserID     uint      `json:"user_id"`
	VideoID    uint      `json:"video_id"`
	OccurredAt time.Time `json:"occurred_at"`
}

type LikeMQ struct {
	ch *amqp.Channel
}

func NewLikeMQ(base *Client) (*LikeMQ, error) {
	if base == nil {
		return nil, errors.New("rabbitmq client is nil")
	}

	ch, err := base.NewChannel()
	if err != nil {
		return nil, err
	}

	if err := DeclareTopic(ch, likeExchange, likeQueue, likeBindingKey); err != nil {
		ch.Close()
		return nil, err
	}

	return &LikeMQ{ch: ch}, nil
}

func (l *LikeMQ) Like(ctx context.Context, userID, videoID uint) error {
	return l.publish(ctx, "like", likeLikeRK, userID, videoID)
}

func (l *LikeMQ) Unlike(ctx context.Context, userID, videoID uint) error {
	return l.publish(ctx, "unlike", likeUnlikeRK, userID, videoID)
}

func (l *LikeMQ) publish(ctx context.Context, action, routingKey string, userID, videoID uint) error {
	if l == nil || l.ch == nil {
		return errors.New("like mq is not initialized")
	}
	if userID == 0 || videoID == 0 {
		return errors.New("userID and videoID are required")
	}

	eventID, err := newEventID(16)
	if err != nil {
		return err
	}

	return PublishJSON(ctx, l.ch, likeExchange, routingKey, LikeEvent{
		EventID:    eventID,
		Action:     action,
		UserID:     userID,
		VideoID:    videoID,
		OccurredAt: time.Now(),
	})
}

func (l *LikeMQ) Close() error {
	if l == nil || l.ch == nil {
		return nil
	}
	return l.ch.Close()
}
