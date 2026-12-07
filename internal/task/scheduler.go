package task

import (
	"context"
	"log/slog"
	"time"

	"biligo/internal/database"
)

func ScheduleSources(ctx context.Context, db *database.DB, logger *slog.Logger, interval time.Duration, override bool) {
	if db.ReadOnly {
		return
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var nextSizeBackfill time.Time
	var nextDanmakuScan time.Time
	for ctx.Err() == nil {
		now := time.Now()
		if !now.Before(nextSizeBackfill) {
			if err := db.QueueVideoSizeBackfill(ctx); err != nil && ctx.Err() == nil {
				logger.Error("queue video size backfill", "error", err)
			}
			nextSizeBackfill = now.Add(time.Minute)
		}
		if !now.Before(nextDanmakuScan) {
			if _, err := db.QueueScheduledDanmaku(ctx, now); err != nil && ctx.Err() == nil {
				logger.Error("queue scheduled danmaku", "error", err)
			}
			nextDanmakuScan = now.Add(time.Minute)
		}
		if !override || interval > 0 {
			if _, err := db.ScheduleConfiguredSourceScans(ctx, now, interval, override, false); err != nil && ctx.Err() == nil {
				logger.Error("schedule source scans", "error", err)
			}
		}
		if err := db.QueueScanNotifications(ctx); err != nil && ctx.Err() == nil {
			logger.Error("queue scan notifications", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
