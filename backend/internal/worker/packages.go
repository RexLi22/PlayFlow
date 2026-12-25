package worker

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"gorm.io/gorm"
	"playflow/internal/game"
	"playflow/internal/middleware/rabbitmq"
	cacheclient "playflow/internal/middleware/redis"
)

func RunLaunches(ctx context.Context, ch *amqp.Channel, db *gorm.DB, cache *cacheclient.Client) error {
	return runJobs(ctx, ch, rabbitmq.LaunchQueue, func(msg game.OutboxMsg) error {
		if msg.EventType != game.EventLaunch || msg.GameID == 0 {
			return errInvalidJob
		}
		return game.ApplyLaunch(ctx, db, cache, msg.ID)
	})
}

func RunPackages(ctx context.Context, ch *amqp.Channel, packages *game.Packages) error {
	return runJobs(ctx, ch, rabbitmq.PackageQueue, func(msg game.OutboxMsg) error {
		if msg.PackageID == 0 {
			return errInvalidJob
		}
		switch msg.EventType {
		case game.EventPackageUploaded:
			return packages.Process(ctx, msg.PackageID)
		case game.EventVersionRetired:
			if msg.GameID != 0 {
				return packages.CleanupVersion(ctx, msg.GameID, msg.PackageID)
			}
		}
		return errInvalidJob
	})
}

var errInvalidJob = errors.New("invalid job")

func runJobs(ctx context.Context, ch *amqp.Channel, queue string, handle func(game.OutboxMsg) error) error {
	if err := ch.Qos(1, 0, false); err != nil {
		return err
	}
	stream, err := ch.ConsumeWithContext(ctx, queue, "", false, false, false, false, nil)
	if err != nil {
		return err
	}
	for d := range stream {
		var msg game.OutboxMsg
		if json.Unmarshal(d.Body, &msg) != nil || msg.ID == 0 {
			_ = d.Reject(false)
			continue
		}
		if err := handle(msg); err != nil {
			log.Printf("%s event %d: %v", queue, msg.ID, err)
			if errors.Is(err, errInvalidJob) {
				_ = d.Reject(false)
				continue
			}
			time.Sleep(time.Second)
			if err := d.Nack(false, true); err != nil {
				return err
			}
		} else if err := d.Ack(false); err != nil {
			return err
		}
	}
	return ctx.Err()
}
