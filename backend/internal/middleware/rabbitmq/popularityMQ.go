package rabbitmq

import (
	"context"
	"errors"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	popularityExchange   = "game.popularity.events"
	popularityQueue      = "game.popularity.events.queue"
	popularityBindingKey = "game.popularity.*"

	popularityUpdateRK = "game.popularity.update"
)

// PopularityQueueName 供消费者声明要消费的队列名。
const PopularityQueueName = popularityQueue

type PopularityEvent struct {
	EventID    string    `json:"event_id"`
	GameID     uint      `json:"game_id"`
	Change     int64     `json:"change"`
	OccurredAt time.Time `json:"occurred_at"`
}

type PopularityMQ struct {
	ch *amqp.Channel
}

func NewPopularityMQ(base *Client) (*PopularityMQ, error) {
	if base == nil {
		return nil, errors.New("rabbitmq client is nil")
	}

	ch, err := base.NewChannel()
	if err != nil {
		return nil, err
	}

	if err := DeclareTopic(ch, popularityExchange, popularityQueue, popularityBindingKey); err != nil {
		ch.Close()
		return nil, err
	}

	return &PopularityMQ{ch: ch}, nil
}

func (p *PopularityMQ) Update(ctx context.Context, gameID uint, change int64) error {
	if p == nil || p.ch == nil {
		return errors.New("popularity mq is not initialized")
	}
	if gameID == 0 || change == 0 {
		return errors.New("gameID and change are required")
	}

	id, err := newEventID(16)
	if err != nil {
		return err
	}

	event := PopularityEvent{
		EventID:    id,
		GameID:     gameID,
		Change:     change,
		OccurredAt: time.Now().UTC(),
	}
	return PublishJSON(ctx, p.ch, popularityExchange, popularityUpdateRK, event)
}

func (p *PopularityMQ) Close() error {
	if p == nil || p.ch == nil {
		return nil
	}
	return p.ch.Close()
}
