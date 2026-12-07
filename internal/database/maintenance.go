package database

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var ErrMaintenanceAction = errors.New("未知的数据库维护操作")
var ErrFileLogsUnavailable = errors.New("biligo 使用标准输出记录日志，日志保留由运行环境管理")

const backupTimestamp = "20060102-150405"

type MaintenanceResult struct {
	Success         bool    `json:"success"`
	Message         string  `json:"message"`
	RemovedRows     *int64  `json:"removed_rows"`
	BackupPath      *string `json:"backup_path"`
	BackupSizeBytes *int64  `json:"backup_size_bytes"`
	SizeBeforeBytes *int64  `json:"size_before_bytes"`
	SizeAfterBytes  *int64  `json:"size_after_bytes"`
}

type BackupInfo struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
	CreatedAt string `json:"created_at"`
	IsImport  bool   `json:"is_import"`
}

func (db *DB) mainDatabasePath(ctx context.Context) (string, error) {
	var path string
	err := db.SQL.QueryRowContext(ctx, "SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path)
	return path, err
}

func (db *DB) Backups(ctx context.Context) ([]BackupInfo, error) {
	path, err := db.mainDatabasePath(ctx)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	backups := make([]BackupInfo, 0)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := entry.Name()
		if name == filepath.Base(path) || !strings.HasSuffix(name, ".sqlite") {
			continue
		}
		stem, isImport := strings.CutPrefix(name, "data-import-")
		if !isImport {
			var isBackup bool
			stem, isBackup = strings.CutPrefix(name, "data-backup-")
			if !isBackup {
				continue
			}
		}
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		createdAt := info.ModTime().Local()
		if len(stem) >= len(backupTimestamp) {
			if timestamp, err := time.ParseInLocation(backupTimestamp, stem[:len(backupTimestamp)], time.Local); err == nil {
				createdAt = timestamp
			}
		}
		backups = append(backups, BackupInfo{name, filepath.Join(dir, name), info.Size(), createdAt.Format(time.DateTime), isImport})
	}
	slices.SortStableFunc(backups, func(a, b BackupInfo) int {
		return strings.Compare(b.CreatedAt, a.CreatedAt)
	})
	return backups, nil
}

func (db *DB) Maintain(ctx context.Context, action string) (MaintenanceResult, error) {
	switch action {
	case "backup":
		return db.createBackup(ctx)
	case "clean_logs":
		return MaintenanceResult{}, ErrFileLogsUnavailable
	case "vacuum", "clear_image_cache", "clear_ai_history", "clear_queue_history", "clean_orphans":
		if db.ReadOnly {
			return MaintenanceResult{}, ErrCatalogReadOnly
		}
	default:
		return MaintenanceResult{}, ErrMaintenanceAction
	}
	if action == "vacuum" {
		return db.vacuum(ctx)
	}
	var table, statement, label string
	switch action {
	case "clear_image_cache":
		table, statement, label = "image_proxy_cache", "DELETE FROM image_proxy_cache", "图片代理缓存"
	case "clear_ai_history":
		table, statement, label = "ai_conversation_history", "DELETE FROM ai_conversation_history", "AI 对话历史"
	case "clear_queue_history":
		table, statement, label = "task_queue", "DELETE FROM task_queue WHERE status IN ('completed','failed')", "任务队列历史"
	case "clean_orphans":
		table, statement, label = "page", "DELETE FROM page WHERE NOT EXISTS (SELECT 1 FROM video WHERE video.id=page.video_id)", "无主分P"
	}
	removed, err := db.deleteMaintenanceRows(ctx, table, statement)
	if err != nil {
		return MaintenanceResult{}, err
	}
	return MaintenanceResult{Success: true, Message: fmt.Sprintf("已清理%s %d 条", label, removed), RemovedRows: &removed}, nil
}

func (db *DB) ClearSourceAIHistory(ctx context.Context, kind ScanSourceKind, id int32) (int64, error) {
	if db.ReadOnly {
		return 0, ErrCatalogReadOnly
	}
	if !kind.Supported() || id <= 0 {
		return 0, ErrSourceTypeUnsupported
	}
	sourceKey := fmt.Sprintf("%s_%d", kind, id)
	return db.deleteMaintenanceRows(ctx, "ai_conversation_history",
		"DELETE FROM ai_conversation_history WHERE source_key=?", sourceKey)
}

func (db *DB) deleteMaintenanceRows(ctx context.Context, table, statement string, args ...any) (int64, error) {
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name=?)", table).Scan(&exists); err != nil {
		return 0, err
	}
	var removed int64
	if exists {
		result, err := tx.ExecContext(ctx, statement, args...)
		if err != nil {
			return 0, err
		}
		removed, err = result.RowsAffected()
		if err != nil {
			return 0, err
		}
	}
	return removed, tx.Commit()
}

func (db *DB) createBackup(ctx context.Context) (MaintenanceResult, error) {
	path, err := db.mainDatabasePath(ctx)
	if err != nil {
		return MaintenanceResult{}, err
	}
	before, err := os.Stat(path)
	if err != nil {
		return MaintenanceResult{}, err
	}
	base := "data-backup-" + time.Now().Format(backupTimestamp)
	for number := 0; ; number++ {
		if err := ctx.Err(); err != nil {
			return MaintenanceResult{}, err
		}
		name := base
		if number > 0 {
			name = fmt.Sprintf("%s-%d", base, number)
		}
		dest := filepath.Join(filepath.Dir(path), name+".sqlite")
		_, err := SnapshotDatabase(ctx, path, dest)
		if errors.Is(err, ErrSnapshotExists) {
			continue
		}
		if err != nil {
			return MaintenanceResult{}, err
		}
		backup, err := os.Stat(dest)
		if err != nil {
			return MaintenanceResult{}, err
		}
		size, originalSize := backup.Size(), before.Size()
		return MaintenanceResult{Success: true, Message: "数据库已备份到 " + dest,
			BackupPath: &dest, BackupSizeBytes: &size, SizeBeforeBytes: &originalSize}, nil
	}
}

func (db *DB) vacuum(ctx context.Context) (MaintenanceResult, error) {
	path, err := db.mainDatabasePath(ctx)
	if err != nil {
		return MaintenanceResult{}, err
	}
	conn, err := db.SQL.Conn(ctx)
	if err != nil {
		return MaintenanceResult{}, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		return MaintenanceResult{}, err
	}
	before, err := os.Stat(path)
	if err != nil {
		return MaintenanceResult{}, err
	}
	if _, err := conn.ExecContext(ctx, "VACUUM"); err != nil {
		return MaintenanceResult{}, err
	}
	if _, err := conn.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		return MaintenanceResult{}, err
	}
	after, err := os.Stat(path)
	if err != nil {
		return MaintenanceResult{}, err
	}
	beforeSize, afterSize := before.Size(), after.Size()
	return MaintenanceResult{Success: true, Message: fmt.Sprintf("数据库已压缩：%d → %d 字节", beforeSize, afterSize),
		SizeBeforeBytes: &beforeSize, SizeAfterBytes: &afterSize}, nil
}
