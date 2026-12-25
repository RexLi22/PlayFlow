package rabbitmq

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	LaunchQueue        = "game.launch.queue"
	LaunchRoute        = "launch.record"
	JobsExchange       = "game.jobs"
	PackageQueue       = "game.package.queue"
	PackageRoute       = "package.process"
	timelineExchange   = "game.timeline.events"
	timelineQueue      = "game.timeline.update.queue"
	timelineBindingKey = "game.timeline.*"
	timelinePublishRK  = "game.timeline.publish"
)

// TimelineEvent 是"游戏已发布"事件的消息体。
type TimelineEvent struct {
	EventID    string    `json:"event_id"`
	GameID     uint      `json:"game_id"`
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

	if err := DeclareFanoutTopic(ch); err != nil {
		ch.Close()
		return nil, err
	}
	if err := DeclareTopic(ch, JobsExchange, PackageQueue, PackageRoute); err != nil {
		ch.Close()
		return nil, err
	}
	if err := DeclareTopic(ch, JobsExchange, LaunchQueue, LaunchRoute); err != nil {
		ch.Close()
		return nil, err
	}
	if err := ch.Confirm(false); err != nil {
		ch.Close()
		return nil, err
	}
	return &TimelineMQ{ch: ch}, nil
}

func (t *TimelineMQ) PublishGame(
	ctx context.Context,
	gameID uint,
	createTime time.Time,
) error {
	if t == nil || t.ch == nil {
		return errors.New("timeline mq is not initialized")
	}
	if gameID == 0 {
		return errors.New("gameID is required")
	}

	eventID, err := newEventID(16)
	if err != nil {
		return err
	}

	return t.PublishConfirmed(ctx, timelineExchange, timelinePublishRK, TimelineEvent{
		EventID:    eventID,
		GameID:     gameID,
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

// 专用 Outbox 通道串行等待发布确认，超时或否认时保留待投递记录。
func (t *TimelineMQ) PublishConfirmed(ctx context.Context, exchange, key string, value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	confirm, err := t.ch.PublishWithDeferredConfirmWithContext(ctx, exchange, key, false, false, amqp.Publishing{
		ContentType: "application/json", DeliveryMode: amqp.Persistent, Body: body, Timestamp: time.Now()})
	if err != nil {
		return err
	}
	if confirm == nil {
		return errors.New("publish confirmation unavailable")
	}
	ok, err := confirm.WaitContext(ctx)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("broker rejected event")
	}
	return nil
}
