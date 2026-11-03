package rabbitmq

import (
	"context"
	"errors"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	commentExchange   = "comment.events"
	commentQueue      = "comment.events.queue"
	commentBindingKey = "comment.*"

	commentPublishRK = "comment.publish"
	commentDeleteRK  = "comment.delete"
)

// CommentQueueName 供消费者声明要消费的队列名，避免 main 里写字面量。
const CommentQueueName = commentQueue

// CommentEvent 是一条评论事件；publish 用它携带评论内容。
type CommentEvent struct {
	EventID    string    `json:"event_id"`
	Action     string    `json:"action"`
	CommentID  uint      `json:"comment_id,omitempty"`
	Username   string    `json:"username,omitempty"`
	VideoID    uint      `json:"video_id,omitempty"`
	AuthorID   uint      `json:"author_id,omitempty"`
	Content    string    `json:"content,omitempty"`
	OccurredAt time.Time `json:"occurred_at"`
}

type CommentMQ struct {
	ch *amqp.Channel
}

func NewCommentMQ(base *Client) (*CommentMQ, error) {
	if base == nil {
		return nil, errors.New("rabbitmq client is nil")
	}

	ch, err := base.NewChannel()
	if err != nil {
		return nil, err
	}

	if err := DeclareTopic(ch, commentExchange, commentQueue, commentBindingKey); err != nil {
		ch.Close()
		return nil, err
	}

	return &CommentMQ{ch: ch}, nil
}

func (c *CommentMQ) Publish(ctx context.Context, username string, videoID, authorID uint, content string) error {
	return c.publish(ctx, "publish", commentPublishRK, CommentEvent{
		Username: username,
		VideoID:  videoID,
		AuthorID: authorID,
		Content:  content,
	})
}

func (c *CommentMQ) Delete(ctx context.Context, commentID uint) error {
	return c.publish(ctx, "delete", commentDeleteRK, CommentEvent{
		CommentID: commentID,
	})
}

func (c *CommentMQ) publish(ctx context.Context, action, routingKey string, evt CommentEvent) error {
	if c == nil || c.ch == nil {
		return errors.New("comment mq is not initialized")
	}

	id, err := newEventID(16)
	if err != nil {
		return err
	}

	evt.EventID = id
	evt.Action = action
	evt.OccurredAt = time.Now().UTC()
	return PublishJSON(ctx, c.ch, commentExchange, routingKey, evt)
}

func (c *CommentMQ) Close() error {
	if c == nil || c.ch == nil {
		return nil
	}
	return c.ch.Close()
}
