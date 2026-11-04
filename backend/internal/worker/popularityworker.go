package worker

import (
	"context"
	"encoding/json"
	"feed-video/internal/middleware/rabbitmq"
	redis2 "feed-video/internal/middleware/redis"
	"feed-video/internal/video"
	"log"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

const popularityMaxRetries = 3

func StartPopularityConsumer(
	rmq *rabbitmq.Client,
	cache *redis2.Client,
	queueName string,
) {
	if rmq == nil || cache == nil {
		log.Printf("Popularity consumer disabled: rabbitmq or redis is not initialized")
		return
	}
	go func() {
		for {
			ch, err := rmq.NewChannel()
			if err != nil {
				log.Printf("popularity consumer: create channel failed: %v, retry in 5s", err)
				time.Sleep(5 * time.Second)
				continue
			}

			if err := ch.Qos(10, 0, false); err != nil {
				log.Printf("popularity consumer: set qos failed: %v", err)
			}

			deliveries, err := ch.Consume(queueName, "", false, false, false, false, nil)
			if err != nil {
				log.Printf("popularity consumer: register consume failed: %v, retry in 5s", err)
				if closeErr := ch.Close(); closeErr != nil {
					log.Printf("popularity consumer: close channel failed: %v", closeErr)
				}
				time.Sleep(5 * time.Second)
				continue
			}

			log.Printf("popularity consumer ready: queue=%s", queueName)

			for delivery := range deliveries {
				handlePopularityDelivery(cache, delivery)
			}

			if closeErr := ch.Close(); closeErr != nil {
				log.Printf("popularity consumer: close channel failed: %v", closeErr)
			}
			log.Printf("popularity consumer: channel closed, retry in 5s")
			time.Sleep(5 * time.Second)
		}
	}()
}

func handlePopularityDelivery(cache *redis2.Client, delivery amqp.Delivery) {
	var event rabbitmq.PopularityEvent
	if err := json.Unmarshal(delivery.Body, &event); err != nil {
		log.Printf("popularity consumer: decode event failed: %v", err)
		delivery.Ack(false)
		return
	}

	for i := 0; i <= popularityMaxRetries; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		applyErr := applyPopularityEvent(ctx, cache, &event)
		cancel()

		if applyErr == nil {
			delivery.Ack(false)
			return
		}
		if i >= popularityMaxRetries {
			log.Printf(
				"popularity consumer: retry %d times failed, drop: event_id=%s err=%v",
				popularityMaxRetries, event.EventID, applyErr,
			)
			delivery.Ack(false)
			return
		}

		wait := time.Duration(1<<uint(i)) * time.Second
		log.Printf(
			"popularity consumer: apply failed, retry in %v (%d/%d): event_id=%s err=%v",
			wait, i+1, popularityMaxRetries, event.EventID, applyErr,
		)
		time.Sleep(wait)
	}
}

func applyPopularityEvent(
	ctx context.Context,
	cache *redis2.Client,
	event *rabbitmq.PopularityEvent,
) error {
	if event.VideoID == 0 || event.Change == 0 {
		return nil
	}
	video.UpdatePopularityCache(ctx, cache, event.VideoID, event.Change)
	return nil
}
