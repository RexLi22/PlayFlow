package rabbitmq

import (
	"errors"

	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	FanoutQueueName = "feed.fanout.queue"

	fanoutExchange   = "video.timeline.events"
	fanoutBindingKey = "video.timeline.publish"
)

// DeclareFanoutTopic 复用视频发布时间线交换机，只额外声明一个队列。
// 发布事务和 Outbox 完全不用改：同一条视频发布事件会被两个队列各收一份。
func DeclareFanoutTopic(ch *amqp.Channel) error {
	if ch == nil {
		return errors.New("channel is not initialized")
	}
	return DeclareTopic(ch, fanoutExchange, FanoutQueueName, fanoutBindingKey)
}
