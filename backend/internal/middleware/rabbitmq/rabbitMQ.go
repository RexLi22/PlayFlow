package rabbitmq

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"feed-video/internal/config"
	"fmt"
	"log"
	"strconv"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// Client 只管理 Connection；Channel 由发布器/消费者按需创建。
type Client struct {
	conn *amqp.Connection
}

func NewFromConfig(cfg config.RabbitMQConfig) (*Client, error) {
	url := "amqp://" + cfg.Username + ":" + cfg.Password +
		"@" + cfg.Host + ":" + strconv.Itoa(cfg.Port) + "/"

	conn, err := amqp.Dial(url)
	if err != nil {
		return nil, fmt.Errorf("dial rabbitmq: %w", err)
	}

	return &Client{conn: conn}, nil
}

func (c *Client) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

func (c *Client) NewChannel() (*amqp.Channel, error) {
	if c == nil || c.conn == nil {
		return nil, errors.New("rabbitmq connection is not initialized")
	}
	return c.conn.Channel()
}

// DeclareTopic 声明一个持久化的 topic 交换机 + 持久化队列 + 绑定。
// 三个参数必须一起给：只声明交换机不绑定，消息会因为没有匹配队列而丢弃。
func DeclareTopic(ch *amqp.Channel, exchange string, queue string, bindingKey string) error {
	if ch == nil {
		return errors.New("channel is not initialized")
	}
	if exchange == "" || queue == "" || bindingKey == "" {
		return errors.New("exchange/queue/bindingKey is required")
	}

	if err := ch.ExchangeDeclare(
		exchange,
		"topic",
		true,  // durable：broker 重启后交换机还在
		false, // autoDelete：没有队列绑定时也不删除
		false, // internal：不供客户端直接发布
		false, // noWait
		nil,
	); err != nil {
		return err
	}

	q, err := ch.QueueDeclare(
		queue,
		true,  // durable：broker 重启后队列还在
		false, // autoDelete
		false, // exclusive：不独占，允许其他连接消费
		false, // noWait
		amqp.Table{"x-dead-letter-exchange": DLXExchange},
	)
	if err != nil {
		return err
	}

	if err := ch.QueueBind(
		q.Name,
		bindingKey,
		exchange,
		false,
		nil,
	); err != nil {
		return err
	}

	if err := DeclareDLX(ch, queue); err != nil {
		log.Printf("DLX declare failed for %s: %v", queue, err)
	}
	return nil
}

// PublishJSON 把 payload 序列化成 JSON 后按持久化方式投递。
func PublishJSON(
	ctx context.Context,
	ch *amqp.Channel,
	exchange string,
	routingKey string,
	payload any,
) error {
	if ch == nil {
		return errors.New("channel is not initialized")
	}
	if exchange == "" || routingKey == "" {
		return errors.New("exchange and routingKey are required")
	}

	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	return ch.PublishWithContext(ctx, exchange, routingKey, false, false, amqp.Publishing{
		ContentType:  "application/json",
		DeliveryMode: amqp.Persistent, // 消息落盘，配合 durable 队列才能熬过重启
		Timestamp:    time.Now(),
		Body:         b,
	})
}

func newEventID(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
