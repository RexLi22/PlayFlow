package rabbitmq

import (
	"context"
	"errors"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	timelineExchange   = "video.timeline.events"
	timelineQueue      = "video.timeline.update.queue"
	timelineBindingKey = "video.timeline.*"
	timelinePublishRK  = "video.timeline.publish"
)

// TimelineEvent 是"视频已发布"事件的消息体。
type TimelineEvent struct {
	EventID    string    `json:"event_id"`
	VideoID    uint      `json:"video_id"`
	CreateTime int64     `json:"create_time"` // 毫秒，作为 ZSET 的 score
	OccurredAt time.Time `json:"occurred_at"`
}

// TimelineMQ 持有一个专用 Channel，只给 Outbox 发布器用。
type TimelineMQ struct {
	ch *amqp.Channel
}

func NewTimelineMQ(base *Client) (*TimelineMQ, error) {
	if base == nil {
		return nil, errors.New("rabbitmq client is nil")
	}

	ch, err := base.NewChannel()
	if err != nil {
		return nil, err
	}

	if err := DeclareTopic(ch, timelineExchange, timelineQueue, timelineBindingKey); err != nil {
		ch.Close()
		return nil, err
	}

	return &TimelineMQ{ch: ch}, nil
}

func (t *TimelineMQ) PublishVideo(
	ctx context.Context,
	videoID uint,
	createTime time.Time,
) error {
	if t == nil || t.ch == nil {
		return errors.New("timeline mq is not initialized")
	}
	if videoID == 0 {
		return errors.New("videoID is required")
	}

	eventID, err := newEventID(16)
	if err != nil {
		return err
	}

	return PublishJSON(ctx, t.ch, timelineExchange, timelinePublishRK, TimelineEvent{
		EventID:    eventID,
		VideoID:    videoID,
		CreateTime: createTime.UnixMilli(),
		OccurredAt: time.Now(),
	})
}

func (t *TimelineMQ) Close() error {
	if t == nil || t.ch == nil {
		return nil
	}
	return t.ch.Close()
}
