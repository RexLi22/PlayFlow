package worker

import (
	"context"
	"encoding/json"
	"errors"
	"feed-video/internal/middleware/rabbitmq"
	social2 "feed-video/internal/social"
	"log"
	"time"

	"github.com/go-sql-driver/mysql"
	amqp "github.com/rabbitmq/amqp091-go"
)

const socialMaxRetries = 3

func StartSocialConsumer(
	rmq *rabbitmq.Client,
	socialRepo *social2.SocialRepo,
	queueName string,
) {
	if rmq == nil || socialRepo == nil {
		log.Printf("Social consumer disabled: rabbitmq or repository is not initialized")
		return
	}
	go func() {
		for {
			ch, err := rmq.NewChannel()
			if err != nil {
				log.Printf("social consumer: create channel failed: %v, retry in 5s", err)
				time.Sleep(5 * time.Second)
				continue
			}

			if err := ch.Qos(10, 0, false); err != nil {
				log.Printf("social consumer: set qos failed: %v", err)
			}

			deliveries, err := ch.Consume(queueName, "", false, false, false, false, nil)
			if err != nil {
				log.Printf("social consumer: register consume failed: %v, retry in 5s", err)
				if closeErr := ch.Close(); closeErr != nil {
					log.Printf("social consumer: close channel failed: %v", closeErr)
				}
				time.Sleep(5 * time.Second)
				continue
			}

			log.Printf("social consumer ready: queue=%s", queueName)

			for delivery := range deliveries {
				handleSocialDelivery(socialRepo, delivery)
			}

			if closeErr := ch.Close(); closeErr != nil {
				log.Printf("social consumer: close channel failed: %v", closeErr)
			}
			log.Printf("social consumer: channel closed, retry in 5s")
			time.Sleep(5 * time.Second)
		}
	}()
}

func handleSocialDelivery(repo *social2.SocialRepo, delivery amqp.Delivery) {
	var event rabbitmq.SocialEvent
	if err := json.Unmarshal(delivery.Body, &event); err != nil {
		log.Printf("social consumer: decode event failed: %v", err)
		delivery.Ack(false)
		return
	}
	for i := 0; i <= socialMaxRetries; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		applyErr := applySocialEvent(ctx, repo, &event)
		cancel()

		if applyErr == nil {
			delivery.Ack(false)
			return
		}
		if i >= socialMaxRetries {
			log.Printf(
				"social consumer: retry %d times failed, drop: event_id=%s err=%v",
				socialMaxRetries, event.EventID, applyErr,
			)
			delivery.Ack(false)
			return
		}
		wait := time.Duration(1<<uint(i)) * time.Second
		log.Printf(
			"social consumer: apply failed, retry in %v (%d/%d): event_id=%s err=%v",
			wait, i+1, socialMaxRetries, event.EventID, applyErr,
		)
		time.Sleep(wait)
	}
}

func applySocialEvent(ctx context.Context, repo *social2.SocialRepo, event *rabbitmq.SocialEvent) error {
	if event.FollowerID == 0 || event.VloggerID == 0 {
		return nil
	}
	switch event.Action {
	case "follow":
		err := repo.Follow(ctx, &social2.Social{
			FollowerID: event.FollowerID,
			VloggerID:  event.VloggerID,
		})
		if err == nil {
			return nil
		}
		var mysqlErr *mysql.MySQLError
		if errors.As(err, &mysqlErr) && mysqlErr.Number == 1062 {
			return nil
		}
		return err
	case "unfollow":
		return repo.Unfollow(ctx, &social2.Social{
			FollowerID: event.FollowerID,
			VloggerID:  event.VloggerID,
		})
	default:
		log.Printf("social consumer: unknown action %q, drop", event.Action)
		return nil
	}
}
