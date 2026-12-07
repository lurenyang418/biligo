package database

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportRestoreAppliesOnRestartAndKeepsBothBackups(t *testing.T) {
	ctx := t.Context()
	source, sourcePath := newQueueDB(t)
	if err := source.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := source.SQL.ExecContext(ctx, "INSERT INTO video(bvid,name) VALUES ('from-backup','fixture')"); err != nil {
		t.Fatal(err)
	}
	snapshot := sourcePath + ".snapshot"
	if _, err := SnapshotDatabase(ctx, sourcePath, snapshot); err != nil {
		t.Fatal(err)
	}

	live, livePath := newQueueDB(t)
	if err := live.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := live.SQL.ExecContext(ctx, "INSERT INTO video(bvid,name) VALUES ('live','fixture')"); err != nil {
		t.Fatal(err)
	}
	lock, err := LockDatabase(livePath)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if other, err := LockDatabase(livePath); err == nil {
		other.Close()
		t.Fatal("second process lock unexpectedly available")
	}
	if _, err := live.ImportRestore(ctx, strings.NewReader("invalid SQLite")); !errors.Is(err, ErrInvalidRestore) {
		t.Fatalf("invalid upload: %v", err)
	}
	input, err := os.Open(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	name, err := live.ImportRestore(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	assertRestoreVideo(t, live, "live")
	if _, err := live.StageRestore(ctx, name); !errors.Is(err, ErrRestorePending) {
		t.Fatalf("duplicate staging: %v", err)
	}
	list, err := live.Backups(ctx)
	if err != nil || len(list) != 1 || !list[0].IsImport {
		t.Fatalf("backup list: %+v (%v)", list, err)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}

	previous, err := ApplyPendingRestore(ctx, livePath)
	if err != nil || previous == "" {
		t.Fatalf("apply restore: %q (%v)", previous, err)
	}
	reopened, err := Open(ctx, livePath)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	assertRestoreVideo(t, reopened, "from-backup")
	if _, err := reopened.SQL.ExecContext(ctx, "UPDATE video SET bvid='modified'"); err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct{ path, want string }{{previous, "live"}, {list[0].Path, "from-backup"}} {
		backup, err := openSQL(check.path, true)
		if err != nil {
			t.Fatal(err)
		}
		defer backup.Close()
		assertRestoreVideo(t, &DB{SQL: backup}, check.want)
	}
	if previous, err := ApplyPendingRestore(ctx, livePath); err != nil || previous != "" {
		t.Fatalf("restore should be consumed: %q (%v)", previous, err)
	}
}

func assertRestoreVideo(t *testing.T, db *DB, want string) {
	t.Helper()
	var got string
	if err := db.SQL.QueryRowContext(context.Background(), "SELECT bvid FROM video").Scan(&got); err != nil || got != want {
		t.Fatalf("video = %q, want %q (%v)", got, want, err)
	}
}

func TestStageRestoreMigratesHEICopy(t *testing.T) {
	live, path := newQueueDB(t)
	ctx := t.Context()
	if err := live.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	const name = "data-backup-20261203-120000.sqlite"
	sourcePath := filepath.Join(filepath.Dir(path), name)
	makeHEIFixture(t, sourcePath, 72)
	if selected, err := live.StageRestore(ctx, name); err != nil || selected != name {
		t.Fatalf("stage hei backup: %q (%v)", selected, err)
	}
	original, err := InspectDatabase(ctx, sourcePath)
	if err != nil || original.Kind != "hei" {
		t.Fatalf("original backup changed: %s (%v)", original.Kind, err)
	}
	stage, err := InspectDatabase(ctx, restorePath(path))
	if err != nil || stage.Kind != "biligo" || stage.LegacyMigrationCount != 72 || stage.Counts["video"] != 1 {
		t.Fatalf("staged legacy copy: %+v (%v)", stage, err)
	}
}
