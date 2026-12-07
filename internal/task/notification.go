package task

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"biligo/internal/database"
	"biligo/internal/notification"
)

func ScanNotificationHandler(db *database.DB, sender notification.Sender) Handler {
	return func(ctx context.Context, job database.Task, _ func(int64, int64) error) error {
		var message notification.Message
		if err := json.Unmarshal(job.Payload, &message); err != nil || message.Event != "scan_completion" {
			return errors.New("invalid scan notification message")
		}
		delivered, err := db.ScanNotificationDelivered(ctx, job)
		if err != nil || delivered {
			return err
		}
		config, err := db.NotificationConfig(ctx)
		if err != nil || !config.ScanEnabled || !config.Configured() {
			return err
		}
		deliveryErr := sender.Send(ctx, config, message)
		if deliveryErr == nil {
			// Allow an acknowledged send to record its receipt during shutdown.
			receipt, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			return db.RecordScanNotification(receipt, job, nil)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return errors.Join(deliveryErr, db.RecordScanNotification(ctx, job, deliveryErr))
	}
}
