package database

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

var ErrInvalidRestore = errors.New("备份文件不是有效的可恢复数据库")
var ErrRestorePending = errors.New("已有待恢复的数据库，请先重启服务")
var ErrRestoreTooLarge = errors.New("上传的备份包过大（上限 1 GiB）")

const MaxRestoreUploadBytes int64 = 1 << 30

// LockDatabase holds a process lock until the returned file is closed.
func LockDatabase(path string) (*os.File, error) {
	lock, err := os.OpenFile(path+".biligo.lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lock.Close()
		return nil, fmt.Errorf("acquire biligo database lock: %w", err)
	}
	return lock, nil
}

func restorePath(path string) string { return path + ".restore-pending" }

func (db *DB) StageRestore(ctx context.Context, name string) (string, error) {
	name = strings.TrimSpace(name)
	if strings.ContainsAny(name, "/\\") || strings.Contains(name, "..") ||
		!strings.HasSuffix(name, ".sqlite") ||
		!(strings.HasPrefix(name, "data-backup-") || strings.HasPrefix(name, "data-import-")) {
		return "", ErrInvalidRestore
	}
	path, err := db.restoreTarget(ctx)
	if err != nil {
		return "", err
	}
	source := filepath.Join(filepath.Dir(path), name)
	info, err := os.Lstat(source)
	if err != nil || source == path || !info.Mode().IsRegular() {
		return "", ErrInvalidRestore
	}
	stage, err := prepareRestore(ctx, path, source)
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(filepath.Dir(stage))
	return name, publishRestore(path, stage)
}

func (db *DB) ImportRestore(ctx context.Context, input io.Reader) (string, error) {
	path, err := db.restoreTarget(ctx)
	if err != nil {
		return "", err
	}
	upload, err := os.CreateTemp(filepath.Dir(path), ".biligo-upload-")
	if err != nil {
		return "", err
	}
	defer os.Remove(upload.Name())
	n, copyErr := io.Copy(upload, io.LimitReader(input, MaxRestoreUploadBytes+1))
	if err := errors.Join(copyErr, upload.Close()); err != nil {
		return "", err
	}
	if n > MaxRestoreUploadBytes {
		return "", ErrRestoreTooLarge
	}
	stage, err := prepareRestore(ctx, path, upload.Name())
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(filepath.Dir(stage))
	// Publish the validated snapshot to the backup list before staging it.
	// Use the prepared copy so future restores use the same catalog format.
	base := "data-import-" + time.Now().Format(backupTimestamp)
	for index := 0; ; index++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		name := base + ".sqlite"
		if index > 0 {
			name = fmt.Sprintf("%s-%d.sqlite", base, index)
		}
		destination := filepath.Join(filepath.Dir(path), name)
		if _, err := SnapshotDatabase(ctx, stage, destination); errors.Is(err, ErrSnapshotExists) {
			continue
		} else if err != nil {
			return "", err
		}
		if err := publishRestore(path, stage); err != nil {
			_ = os.Remove(destination)
			return "", err
		}
		return name, nil
	}
}

func (db *DB) restoreTarget(ctx context.Context) (string, error) {
	if db.ReadOnly {
		return "", ErrCatalogReadOnly
	}
	path, err := db.mainDatabasePath(ctx)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(restorePath(path)); err == nil {
		return "", ErrRestorePending
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return path, nil
}

func prepareRestore(ctx context.Context, path, source string) (string, error) {
	dir, err := os.MkdirTemp(filepath.Dir(path), ".biligo-restore-")
	if err != nil {
		return "", err
	}
	success := false
	defer func() {
		if !success {
			_ = os.RemoveAll(dir)
		}
	}()

	stage := filepath.Join(dir, "staged.sqlite")
	report, err := SnapshotDatabase(ctx, source, stage)
	if err != nil {
		return "", errors.Join(ErrInvalidRestore, err)
	}
	if report.Kind != "biligo" {
		return "", ErrInvalidRestore
	}
	// Automatically upgrade a biligo v1 backup to v2 before validating.
	if _, hasFav := report.Counts["favorite"]; hasFav && len(report.MissingColumns["source"]) > 0 {
		opened, openErr := Open(ctx, stage)
		if openErr != nil || opened.ReadOnly {
			if opened != nil {
				_ = opened.Close()
			}
			return "", ErrInvalidRestore
		}
		migErr := opened.InitializeCatalog(ctx)
		closeErr := opened.Close()
		if migErr != nil || closeErr != nil {
			return "", errors.Join(ErrInvalidRestore, migErr, closeErr)
		}
		if err := normalizeSnapshot(ctx, stage); err != nil {
			return "", errors.Join(ErrInvalidRestore, err)
		}
	}
	if err := validateRestore(ctx, stage); err != nil {
		return "", errors.Join(ErrInvalidRestore, err)
	}
	success = true
	return stage, nil
}

func validateRestore(ctx context.Context, path string) error {
	report, err := InspectDatabase(ctx, path)
	if err != nil {
		return err
	}
	if report.Kind != "biligo" || len(report.MissingColumns) != 0 {
		return ErrInvalidRestore
	}
	if err := reportKnownSchema(report); err != nil {
		return err
	}
	// Reject unknown schema versions before the staged file goes live.
	for _, version := range report.BiligoMigrations {
		switch version {
		case bootstrapVersion, taskQueueVersion, catalogVersion, schemaV2Version, watchLaterCatalogVersion, collectionCatalogVersion,
			submissionCatalogVersion, chapterCatalogVersion, chapterSeasonVersion, groupChaptersVersion, mediaMetadataVersion, playStreamCacheVersion, scanNotificationVersion,
			videoSeasonVersion, videoEpisodeNumberVersion, sourceSidecarsVersion, scanStrategyVersion, submissionSeasonsVersion, downloadProgressVersion, downloadAverageVersion, downloadSamplesVersion:
		default:
			return ErrInvalidRestore
		}
	}
	for _, required := range []string{bootstrapVersion, taskQueueVersion, schemaV2Version} {
		found := false
		for _, version := range report.BiligoMigrations {
			found = found || version == required
		}
		if !found {
			return ErrInvalidRestore
		}
	}
	return nil
}

func publishRestore(path, stage string) error {
	pending := restorePath(path)
	if err := os.Link(stage, pending); errors.Is(err, os.ErrExist) {
		return ErrRestorePending
	} else if err != nil {
		return err
	}
	if err := syncRestoreDirectory(path); err != nil {
		return errors.Join(err, os.Remove(pending))
	}
	return nil
}

func syncRestoreDirectory(path string) error {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

// ApplyPendingRestore runs before the live database is opened by the service.
// The caller holds the database process lock and no other SQLite writer is active.
func ApplyPendingRestore(ctx context.Context, path string) (string, error) {
	pending := restorePath(path)
	info, err := os.Lstat(pending)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", ErrInvalidRestore
	}
	if err := validateRestore(ctx, pending); err != nil {
		return "", err
	}
	previous := filepath.Join(filepath.Dir(path), fmt.Sprintf("data-backup-%s-before-restore-%d.sqlite",
		time.Now().Format(backupTimestamp), time.Now().UnixNano()))
	if _, err := SnapshotDatabase(ctx, path, previous); err != nil {
		return "", fmt.Errorf("save database before restore: %w", err)
	}
	// Returning to DELETE mode checkpoints an uncleanly shut down database
	// and requires exclusive SQLite access while switching modes.
	if err := normalizeSnapshot(ctx, path); err != nil {
		return "", fmt.Errorf("checkpoint database before restore: %w", err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("SQLite sidecar still present or inaccessible: %s", suffix)
		}
	}
	if err := os.Rename(pending, path); err != nil {
		return "", err
	}
	return previous, syncRestoreDirectory(path)
}
