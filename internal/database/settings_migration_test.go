package database

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
)

func TestReadOnlyLegacyConfigMigrationPreview(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "legacy.sqlite")
	seed, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.SQL.ExecContext(ctx, `CREATE TABLE config(data TEXT);
		INSERT INTO config VALUES ('{"interval":512,"scan_deleted_videos":null}')`); err != nil {
		_ = seed.Close()
		t.Fatal(err)
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	status, err := db.ConfigMigrationStatus(ctx)
	if err != nil || !status.Pending || !status.LegacyDetected {
		t.Fatalf("migration status = %+v, %v", status, err)
	}
	report, err := db.MigrateConfig(ctx, true)
	if err != nil || report.Applied || !slices.Equal(report.MappedKeys, []string{"interval"}) ||
		!slices.Equal(report.UnmappedKeys, []string{"scan_deleted_videos"}) {
		t.Fatalf("migration preview = %+v, %v", report, err)
	}
	if _, err := db.MigrateConfig(ctx, false); !errors.Is(err, ErrCatalogReadOnly) {
		t.Fatalf("apply to read-only database = %v", err)
	}
}
