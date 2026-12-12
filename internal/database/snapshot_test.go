package database

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSnapshotDatabaseCopiesWALAndPreservesIntegrity(t *testing.T) {
	ctx := context.Background()
	db, source := newQueueDB(t)
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateFavorite(ctx, 42, "fav", "fav", FavoriteOptions{}); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "snapshot.sqlite")
	report, err := SnapshotDatabase(ctx, source, dest)
	if err != nil {
		t.Fatal(err)
	}
	if report.Kind != "biligo" || !report.IntegrityOK || report.ForeignKeyViolations != 0 ||
		len(report.MissingColumns) != 0 || report.Counts["source"] != 1 {
		t.Fatalf("unexpected snapshot report: %+v", report)
	}
	if _, err := SnapshotDatabase(ctx, source, dest); err == nil {
		t.Fatal("duplicate snapshot unexpectedly succeeded")
	}
}

func TestMigrateV1ToV2PreservesAllDataAndCreatesBackup(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "biligo-v1.sqlite")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	v1Schema, err := os.ReadFile("testdata/catalog_v1.sql")
	if err != nil {
		raw.Close()
		t.Fatal(err)
	}
	_, err = raw.Exec(`
		CREATE TABLE config_items (key_name VARCHAR(100) PRIMARY KEY NOT NULL, value_json TEXT NOT NULL, updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP);
		CREATE TABLE config_changes (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, key_name VARCHAR(100) NOT NULL, old_value TEXT, new_value TEXT NOT NULL, changed_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP);
		CREATE TABLE biligo_schema_migrations (version TEXT PRIMARY KEY NOT NULL, applied_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP);
		INSERT INTO biligo_schema_migrations(version) VALUES ('bootstrap-config-v1'),('task-queue-v1'),('catalog-v1'),('media-metadata-v1'),('source-scan-strategy-v1'),('submission-seasons-v1');
		CREATE TABLE task_queue (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			task_type TEXT NOT NULL, task_data TEXT NOT NULL,
			status TEXT NOT NULL DEFAULT 'pending',
			retry_count INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP, updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
			public_id TEXT NOT NULL UNIQUE, dedupe_key TEXT NOT NULL,
			priority INTEGER NOT NULL DEFAULT 0, attempts INTEGER NOT NULL DEFAULT 0, max_attempts INTEGER NOT NULL DEFAULT 3,
			available_at INTEGER NOT NULL DEFAULT 0, lease_until INTEGER, lease_token TEXT,
			cancel_requested INTEGER NOT NULL DEFAULT 0,
			progress_done INTEGER NOT NULL DEFAULT 0, progress_total INTEGER NOT NULL DEFAULT -1,
			last_error TEXT NOT NULL DEFAULT ''
		);
		CREATE TABLE biligo_source_scan_state (
			source_kind TEXT NOT NULL, source_id INTEGER NOT NULL, last_scan_ms INTEGER NOT NULL,
			no_update_streak INTEGER NOT NULL, task_id TEXT NOT NULL, PRIMARY KEY(source_kind,source_id)
		);
		CREATE TABLE biligo_submission_seasons (
			submission_id INTEGER NOT NULL, season_key TEXT NOT NULL, season_number INTEGER,
			title TEXT NOT NULL DEFAULT '', cover TEXT NOT NULL DEFAULT '',
			PRIMARY KEY(submission_id, season_key), UNIQUE(submission_id, season_number)
		);
		CREATE TABLE biligo_page_play_stream_cache (page_id INTEGER PRIMARY KEY, payload_json TEXT NOT NULL, updated_at INTEGER NOT NULL);
	` + string(v1Schema) + `
		ALTER TABLE video ADD COLUMN intro TEXT NOT NULL DEFAULT '';
		ALTER TABLE video ADD COLUMN season_id TEXT;
		ALTER TABLE page ADD COLUMN duration INTEGER NOT NULL DEFAULT 0;
		INSERT INTO favorite(id,f_id,name,path,enabled,keyword_filters,keyword_filter_mode) VALUES(1,1001,'MyFav','fav',1,'["skip"]','blacklist');
		INSERT INTO collection(id,s_id,m_id,type,name,path,enabled) VALUES(1,2001,3001,1,'MyCol','col',1);
		INSERT INTO submission(id,upper_id,upper_name,path,enabled,use_dynamic_api) VALUES(1,4001,'MyUP','sub',1,1);
		INSERT INTO watch_later(id,path,enabled) VALUES(1,'wl',1),(2,'wl2',0);
		INSERT INTO video_source(id,name,path,type,season_id,enabled) VALUES(1,'MyBangumi','bg',1,'ss100',1),(2,'MyCourse','pg',2,'ss200',1);
		INSERT INTO biligo_source_scan_state VALUES('submission',1,1700000000000,2,'old-scan');
		INSERT INTO biligo_submission_seasons VALUES(1,'season-a',1,'Season A','');
		INSERT INTO video(id,bvid,name,favorite_id) VALUES(10,'BV1fav','Fav Video',1);
		INSERT INTO video(id,bvid,name,submission_id,season_id) VALUES(20,'BV1sub','Sub Video',1,'season-a');
		INSERT INTO video(id,bvid,name,source_id,source_type,ep_id) VALUES(30,'BV1bg','EP1',1,1,'ep1'),(31,'BV1dup','DupNull',1,1,NULL),(32,'BV1dup','DupEmpty',1,1,'');
		INSERT INTO page(id,video_id,pid,cid,name) VALUES(100,10,1,500,'p1'),(200,20,1,501,'p1'),(300,30,1,502,'p1'),(301,31,1,503,'p1'),(302,32,1,504,'p1');
		INSERT INTO task_queue(task_type,task_data,status,public_id,dedupe_key) VALUES
			('sync_submission','{"source_id":1}','pending','t-sub','1'),
			('biligo_delete_video_source','{"source_type":"favorite","source_id":1}','pending','t-del','favorite:1');
	`)
	if closeErr := raw.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}

	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if db.ReadOnly {
		t.Fatal("biligo v1 database opened read-only")
	}
	if err := db.InitializeTaskQueue(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}

	// Verify .v1.bak backup was created.
	if _, err := os.Stat(path + ".v1.bak"); err != nil {
		t.Fatalf("expected v1 backup file: %v", err)
	}

	// Verify all 6 sources migrated cleanly.
	sources, err := db.ListVideoSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(sources.Favorite) != 1 || len(sources.Collection) != 1 || len(sources.Submission) != 1 ||
		len(sources.WatchLater) != 2 || len(sources.Bangumi) != 1 || len(sources.Pugv) != 1 {
		t.Fatalf("unexpected migrated sources: %+v", sources)
	}
	fav := sources.Favorite[0]
	if fav.BlacklistKeywords == nil || !reflect.DeepEqual(*fav.BlacklistKeywords, []string{"skip"}) || !fav.CaseSensitive {
		t.Fatalf("legacy keyword_filters not migrated: %+v", fav)
	}
	sub := sources.Submission[0]
	if sub.UpperID == nil || *sub.UpperID != 4001 || sub.UseDynamicAPI == nil || !*sub.UseDynamicAPI {
		t.Fatalf("submission metadata not preserved: %+v", sub)
	}

	// Verify scan state folded into source table.
	var lastScanMS, streak int64
	if err := db.SQL.QueryRowContext(ctx, `SELECT last_scan_ms, no_update_streak FROM source WHERE id=?`, sub.ID).Scan(&lastScanMS, &streak); err != nil || lastScanMS != 1700000000000 || streak != 2 {
		t.Fatalf("scan state not folded: last=%d streak=%d err=%v", lastScanMS, streak, err)
	}

	// Verify video IDs preserved and source_id remapped.
	for _, tc := range []struct {
		videoID  int32
		wantKind string
	}{{10, "favorite"}, {20, "submission"}, {30, "bangumi"}} {
		detail, err := db.GetVideo(ctx, tc.videoID)
		if err != nil || detail.Source == nil || detail.Source.Type != tc.wantKind {
			t.Fatalf("video %d detail = %+v, err=%v", tc.videoID, detail.Source, err)
		}
	}

	// Verify biligo_submission_seasons remapped.
	var mappedSubID int32
	if err := db.SQL.QueryRowContext(ctx, `SELECT submission_id FROM biligo_submission_seasons WHERE season_key='season-a'`).Scan(&mappedSubID); err != nil || mappedSubID != sub.ID {
		t.Fatalf("submission season not remapped: got %d want %d (%v)", mappedSubID, sub.ID, err)
	}

	// Verify task_queue dedupe_key & source_id remapped.
	var dedupeKey string
	var taskSourceID int32
	if err := db.SQL.QueryRowContext(ctx, `SELECT dedupe_key, json_extract(task_data,'$.source_id') FROM task_queue WHERE public_id='t-sub'`).Scan(&dedupeKey, &taskSourceID); err != nil || taskSourceID != sub.ID {
		t.Fatalf("task_queue not remapped: key=%q source_id=%d want %d (%v)", dedupeKey, taskSourceID, sub.ID, err)
	}

	// Verify pending delete_source task was cancelled during migration.
	var delStatus string
	if err := db.SQL.QueryRowContext(ctx, `SELECT status FROM task_queue WHERE public_id='t-del'`).Scan(&delStatus); err != nil || delStatus != TaskCancelled {
		t.Fatalf("pending delete_source not cancelled: %q (%v)", delStatus, err)
	}

	// Verify database integrity and zero obsolete tables.
	report, err := InspectDatabase(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if !report.IntegrityOK || report.ForeignKeyViolations != 0 || report.OrphanPages != 0 || len(report.MissingColumns) != 0 {
		t.Fatalf("post-migration report invalid: %+v", report)
	}
	for _, dropped := range []string{"favorite", "collection", "submission", "watch_later", "video_source", "biligo_source_scan_state", "biligo_page_play_stream_cache", "config_changes"} {
		if _, exists := report.Counts[dropped]; exists {
			t.Fatalf("obsolete table %q still exists after v2 migration", dropped)
		}
	}

	// Verify restoring the .v1.bak backup via ImportRestore auto-upgrades to v2 and normalizes WAL.
	livePath := filepath.Join(t.TempDir(), "live.sqlite")
	live, err := Open(ctx, livePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := live.InitializeEmptyDatabase(ctx); err != nil {
		live.Close()
		t.Fatal(err)
	}
	if err := live.InitializeTaskQueue(ctx); err != nil {
		live.Close()
		t.Fatal(err)
	}
	if err := live.InitializeCatalog(ctx); err != nil {
		live.Close()
		t.Fatal(err)
	}
	bakFile, err := os.Open(path + ".v1.bak")
	if err != nil {
		live.Close()
		t.Fatal(err)
	}
	_, restoreErr := live.ImportRestore(ctx, bakFile)
	_ = bakFile.Close()
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	if restoreErr != nil {
		t.Fatalf("ImportRestore of v1 backup failed: %v", restoreErr)
	}
	if _, err := ApplyPendingRestore(ctx, livePath); err != nil {
		t.Fatalf("ApplyPendingRestore failed: %v", err)
	}
	restoredReport, err := InspectDatabase(ctx, livePath)
	if err != nil {
		t.Fatal(err)
	}
	if !restoredReport.IntegrityOK || restoredReport.ForeignKeyViolations != 0 || restoredReport.JournalMode != "delete" || len(restoredReport.MissingColumns) != 0 {
		t.Fatalf("restored v1 backup report invalid: %+v", restoredReport)
	}
}
