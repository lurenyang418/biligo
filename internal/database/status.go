package database

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"os"
	"slices"
)

type Status struct {
	Path             string      `json:"path"`
	DBSizeBytes      int64       `json:"db_size_bytes"`
	WALSizeBytes     int64       `json:"wal_size_bytes"`
	ReclaimableBytes int64       `json:"reclaimable_bytes"`
	Tables           []TableStat `json:"tables"`
}

type TableStat struct {
	Table string `json:"table"`
	Rows  int64  `json:"rows"`
	Label string `json:"label"`
}

func (db *DB) Status(ctx context.Context) (Status, error) {
	var status Status
	tx, err := db.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return status, err
	}
	defer tx.Rollback()

	if err := tx.QueryRowContext(ctx, "SELECT file FROM pragma_database_list WHERE name='main'").Scan(&status.Path); err != nil {
		return status, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT freelist_count * page_size FROM pragma_freelist_count, pragma_page_size`).Scan(&status.ReclaimableBytes); err != nil {
		return status, err
	}

	status.Tables = []TableStat{
		{Table: "video", Label: "B站视频"},
		{Table: "page", Label: "B站分P"},
		{Table: "video_source", Label: "B站视频源"},
		{Table: "task_queue", Label: "任务队列"},
		{Table: "ai_conversation_history", Label: "AI 对话历史"},
		{Table: "image_proxy_cache", Label: "图片代理缓存"},
		{Table: "config_changes", Label: "配置变更记录"},
		{Table: "config_items", Label: "配置项"},
		{Table: "collection", Label: "合集"},
		{Table: "favorite", Label: "收藏夹"},
		{Table: "watch_later", Label: "稍后再看"},
		{Table: "submission", Label: "UP主投稿"},
		{Table: "collection_season_mapping", Label: "合集季度映射"},
	}
	for i := range status.Tables {
		table := &status.Tables[i]
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM main.sqlite_schema WHERE type='table' AND name=?)", table.Table).Scan(&exists); err != nil {
			return status, err
		}
		if exists {
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM main."+table.Table).Scan(&table.Rows); err != nil {
				return status, err
			}
		}
	}
	slices.SortStableFunc(status.Tables, func(a, b TableStat) int {
		return cmp.Compare(b.Rows, a.Rows)
	})
	if err := tx.Commit(); err != nil {
		return status, err
	}

	file, err := os.Stat(status.Path)
	if err != nil {
		return status, err
	}
	status.DBSizeBytes = file.Size()
	wal, err := os.Stat(status.Path + "-wal")
	if err == nil {
		status.WALSizeBytes = wal.Size()
	} else if !errors.Is(err, os.ErrNotExist) {
		return status, err
	}
	return status, nil
}
