package database

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
)

const heiOverlayVersion = "hei-overlay-v1"

//go:embed migrations/hei_overlay_v1.sql
var heiOverlay string

type HEIMigrationReport struct {
	Backup   DatabaseReport `json:"backup"`
	Migrated DatabaseReport `json:"migrated"`
}

// MigrateHEICopy keeps an untouched SQLite backup, and publishes the migrated
// copy to a new path only after preflight and postflight checks pass.
func MigrateHEICopy(ctx context.Context, source, backup, output string) (HEIMigrationReport, error) {
	var result HEIMigrationReport
	if strings.TrimSpace(backup) == "" || strings.TrimSpace(output) == "" {
		return result, errors.New("backup and migration output paths are required")
	}
	dest, err := filepath.Abs(output)
	if err != nil {
		return result, err
	}
	backupPath, err := filepath.Abs(backup)
	if err != nil {
		return result, err
	}
	if dest == backupPath {
		return result, errors.New("backup and migration output must be distinct")
	}
	if _, err := os.Lstat(dest); err == nil {
		return result, ErrSnapshotExists
	} else if !os.IsNotExist(err) {
		return result, err
	}
	report, err := InspectDatabase(ctx, source)
	if err != nil {
		return result, err
	}
	if err := checkHEIReport(report); err != nil {
		return result, err
	}

	result.Backup, err = SnapshotDatabase(ctx, source, backupPath)
	if err != nil {
		return result, err
	}
	// Recheck the consistent copy, which may include writes committed after
	// the initial inspection completed.
	if err := checkHEIReport(result.Backup); err != nil {
		return result, err
	}
	dir, err := os.MkdirTemp(filepath.Dir(dest), ".biligo-hei-migrate-")
	if err != nil {
		return result, err
	}
	defer os.RemoveAll(dir)
	stage := filepath.Join(dir, "migration.sqlite")
	if _, err := SnapshotDatabase(ctx, backupPath, stage); err != nil {
		return result, err
	}
	if err := installHEIOverlay(ctx, stage); err != nil {
		return result, fmt.Errorf("apply %s: %w", heiOverlayVersion, err)
	}

	db, err := Open(ctx, stage)
	if err != nil {
		return result, err
	}
	if db.ReadOnly || !db.LegacyCatalog {
		_ = db.Close()
		return result, errors.New("migrated copy did not open as a writable legacy catalog")
	}
	err = db.InitializeTaskQueue(ctx)
	if err == nil {
		err = db.InitializeCatalog(ctx)
	}
	if err == nil {
		_, err = db.ListVideoSources(ctx)
	}
	if err == nil {
		_, err = db.ListVideos(ctx, VideoListQuery{})
	}
	if err == nil {
		_, err = db.QueueEntries(ctx)
	}
	err = errors.Join(err, db.Close())
	if err != nil {
		return result, fmt.Errorf("validate migrated catalog: %w", err)
	}

	result.Migrated, err = InspectDatabase(ctx, stage)
	if err != nil {
		return result, err
	}
	if err := reportKnownSchema(result.Migrated); err != nil {
		return result, err
	}
	expectedCounts := maps.Clone(result.Backup.Counts)
	expectedCounts["biligo_page_chapters"] = 0
	expectedCounts["biligo_page_play_stream_cache"] = 0
	expectedCounts["biligo_scan_notification_members"] = 0
	expectedCounts["biligo_scan_notification_videos"] = 0
	expectedCounts["biligo_source_scan_state"] = 0
	expectedCounts["biligo_submission_seasons"] = 0
	expectedCounts["biligo_group_chapter_plan"] = 0
	if !maps.Equal(expectedCounts, result.Migrated.Counts) || !maps.Equal(result.Backup.TaskStates, result.Migrated.TaskStates) ||
		result.Backup.LegacyVersion != result.Migrated.LegacyVersion || result.Backup.LegacyMigrationCount != result.Migrated.LegacyMigrationCount {
		return result, errors.New("migration changed existing table counts, task states or history")
	}
	result.Migrated, err = SnapshotDatabase(ctx, stage, dest)
	return result, err
}

func checkHEIReport(report DatabaseReport) error {
	if err := reportKnownSchema(report); err != nil {
		return err
	}
	if report.Kind != "hei" || report.LegacyHistory != "known_head" && report.LegacyHistory != "known_prefix" || report.LegacyMigrationCount < 70 {
		return errors.New("migration requires a recognized hei history through at least the video skip-reason migration")
	}
	if len(report.MissingColumns) > 0 {
		return errors.New("hei schema is missing columns required by the compatibility catalog")
	}
	return nil
}

func installHEIOverlay(ctx context.Context, path string) error {
	db, err := openSQL(path, false)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Verify the original compound video identity before creating our ledger.
	// SQLite compiles EXPLAIN without executing the insert.
	binds := make([]any, 14)
	plan, err := tx.QueryContext(ctx, "EXPLAIN "+heiUpsertVideo, binds...)
	if err != nil {
		return fmt.Errorf("incompatible hei video identity: %w", err)
	}
	if err := plan.Close(); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, heiOverlay); err != nil {
		return err
	}
	for _, version := range []string{bootstrapVersion, taskQueueVersion, catalogVersion, heiOverlayVersion} {
		if _, err := tx.ExecContext(ctx, "INSERT INTO biligo_schema_migrations(version) VALUES (?)", version); err != nil {
			return err
		}
	}
	return tx.Commit()
}
