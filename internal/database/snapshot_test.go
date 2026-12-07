package database

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"biligo/internal/bilibili"
)

func TestSnapshotIncludesCommittedWALAndLeavesSourceIntact(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	source := filepath.Join(dir, "source.sqlite")
	db, err := openSQL(source, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0;
		CREATE TABLE example (name TEXT);
		INSERT INTO example(rowid,name) VALUES(19,'committed fixture');`); err != nil {
		t.Fatal(err)
	}
	if file, err := os.Stat(source + "-wal"); err != nil || file.Size() == 0 {
		t.Fatalf("test requires active WAL: %v", err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("INSERT INTO example(rowid,name) VALUES(37,'uncommitted fixture')"); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "snapshot.sqlite")
	report, err := SnapshotDatabase(ctx, source, output)
	if err != nil || !report.IntegrityOK || report.JournalMode != "delete" {
		t.Fatalf("snapshot report: %+v %v", report, err)
	}
	restored, err := openSQL(output, true)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var rowid, count int64
	if err := restored.QueryRow("SELECT min(rowid),count(*) FROM example").Scan(&rowid, &count); err != nil || rowid != 19 || count != 1 {
		t.Fatalf("snapshot rowids or visibility: %d %d %v", rowid, count, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := SnapshotDatabase(ctx, source, output); !errors.Is(err, ErrSnapshotExists) {
		t.Fatalf("clobbered existing snapshot: %v", err)
	}
	info, err := os.Stat(output)
	if err != nil || info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("snapshot permissions: %v", err)
	}
	if _, err := os.Stat(output + "-wal"); !os.IsNotExist(err) {
		t.Fatalf("snapshot requires a WAL sidecar: %v", err)
	}
}

func makeHEIFixture(t *testing.T, path string, level int) {
	t.Helper()
	db, err := openSQL(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	schema := strings.Replace(catalogSchema, "favtime INTEGER NOT NULL DEFAULT 0", "favtime TIMESTAMP NOT NULL, upper_id INTEGER NOT NULL, upper_face TEXT NOT NULL, intro TEXT NOT NULL, ctime TIMESTAMP NOT NULL, auto_download BOOLEAN NOT NULL DEFAULT 1, single_page BOOLEAN", 1)
	schema = strings.Replace(schema, "cid INTEGER NOT NULL DEFAULT 0, download_status INTEGER NOT NULL DEFAULT 0,", "cid INTEGER NOT NULL, download_status INTEGER NOT NULL, width INTEGER, duration INTEGER NOT NULL, created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,", 1)
	schema = strings.Replace(schema, "CREATE UNIQUE INDEX video_favorite_bvid ON video(favorite_id,bvid);",
		"CREATE UNIQUE INDEX idx_video_unique ON video(ifnull(collection_id,-1),ifnull(favorite_id,-1),ifnull(watch_later_id,-1),ifnull(submission_id,-1),ifnull(source_id,-1),bvid,ifnull(ep_id,''));", 1)
	sources, otherTables, _ := strings.Cut(schema, `CREATE TABLE "video_source"`)
	required := strings.NewReplacer(
		`"created_at" TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP`, `"created_at" TEXT NOT NULL`,
		`"latest_row_at" TEXT NOT NULL DEFAULT ''`, `"latest_row_at" TEXT NOT NULL`,
		`"scan_deleted_videos" BOOLEAN NOT NULL DEFAULT 0`, `"scan_deleted_videos" BOOLEAN NOT NULL`,
	)
	schema = required.Replace(sources) + `CREATE TABLE "video_source"` + otherTables

	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE seaql_migrations(version TEXT PRIMARY KEY, applied_at INTEGER NOT NULL);
		CREATE TABLE config_items(key_name TEXT PRIMARY KEY,value_json TEXT NOT NULL,updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP NOT NULL);
		CREATE TABLE config_changes(id INTEGER PRIMARY KEY,key_name TEXT NOT NULL,old_value TEXT,new_value TEXT NOT NULL,changed_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP NOT NULL);
		CREATE TABLE task_queue(id INTEGER PRIMARY KEY,task_type TEXT NOT NULL,task_data TEXT NOT NULL,status TEXT NOT NULL,
			retry_count INTEGER DEFAULT 0 NOT NULL,created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP NOT NULL,updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP NOT NULL);
		CREATE TABLE ai_history(id INTEGER PRIMARY KEY, history TEXT);
		INSERT INTO ai_history VALUES(7,'fixture AI history');
		INSERT INTO config_items(key_name,value_json) VALUES('auth_token','"fixture-token"');
		INSERT INTO task_queue(task_type,task_data,status) VALUES('ai_rename_history','{"task_id":"legacy-uuid","payload":"fixture"}','processing');
		INSERT INTO favorite(id,f_id,name,path,created_at,latest_row_at,scan_deleted_videos,enabled)
        VALUES(1,42,'legacy','legacy','2026-12-01 10:00:00','',0,1);
		INSERT INTO video(id,bvid,name,favorite_id,favtime,upper_id,upper_face,intro,ctime) VALUES(11,'BV1abcdefgh2','legacy entry',1,'2026-12-01 10:00:00',1,'','','2026-12-01 10:00:00');
		INSERT INTO page(id,video_id,pid,cid,name,path,download_status,duration) VALUES(1,11,1,99,'legacy page','legacy/downloaded.mp4',56,1);`); err != nil {
		t.Fatal(err)
	}
	for _, v := range strings.Fields(legacyHistory)[:level] {
		if _, err := db.Exec("INSERT INTO seaql_migrations VALUES (?,?)", v, 1); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHEIMigrationCreatesWritableCopyWithoutChangingSourceOrBackup(t *testing.T) {
	ctx := context.Background()
	for _, level := range []int{70, 72} {
		dir := t.TempDir()
		source, backup, output := filepath.Join(dir, "hei.sqlite"), filepath.Join(dir, "backup.sqlite"), filepath.Join(dir, "biligo.sqlite")
		makeHEIFixture(t, source, level)
		report, err := MigrateHEICopy(ctx, source, backup, output)
		if err != nil {
			t.Fatal(err)
		}
		if report.Backup.Kind != "hei" || report.Migrated.Kind != "biligo" || report.Migrated.LegacyMigrationCount != level {
			t.Fatalf("migration classification: %+v", report)
		}
		for _, path := range []string{source, backup} {
			db, err := Open(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			if !db.ReadOnly || db.LegacyCatalog {
				t.Fatal("untouched database opened writable")
			}
			if found, err := db.HasTable(ctx, "biligo_schema_migrations"); err != nil || found {
				t.Fatalf("legacy DB changed: %v %v", found, err)
			}
			_ = db.Close()
		}
		db, err := Open(ctx, output)
		if err != nil {
			t.Fatal(err)
		}
		if db.ReadOnly || !db.LegacyCatalog {
			t.Fatal("migrated copy did not open writable")
		}
		sourceRow, err := db.ScanSource(ctx, FavoriteKind, 1)
		if err != nil {
			t.Fatal(err)
		}
		payload := []byte(`{"source_id":1}`)
		if _, err := db.EnqueueTask(ctx, TaskSpec{Type: SyncFavoriteTask, DedupeKey: "fixture", Payload: payload}); err != nil {
			t.Fatal(err)
		}
		job, err := db.ClaimTask(ctx, []string{SyncFavoriteTask}, time.Minute)
		if err != nil || job == nil {
			t.Fatalf("claim migrated task: %v %v", job, err)
		}
		var video bilibili.Video
		if err := json.Unmarshal([]byte(`{"aid":5,"bvid":"BV1abcdefgh3","title":"new record","copyright":1,"owner":{"mid":42,"name":"fixture"},"pages":[{"cid":100,"page":1,"part":"P1","duration":10}]}`), &video); err != nil {
			t.Fatal(err)
		}
		item := bilibili.FavoriteVideo{FavoritedAt: 1796000000}
		if err := db.SaveSourceVideo(ctx, *job, FavoriteKind, sourceRow, item, video, video.Pages); err != nil {
			t.Fatal(err)
		}
		known, err := db.SyncedSourceVideos(ctx, FavoriteKind, 1)
		if err != nil || len(known) != 2 || known[video.BVID] != item.FavoritedAt {
			t.Fatalf("migrated timestamps: %v %v", known, err)
		}
		laterID, err := db.CreateWatchLater(ctx, "legacy/later", FavoriteOptions{})
		if err != nil {
			t.Fatal(err)
		}
		laterJob, err := db.ClaimTask(ctx, []string{SyncWatchLaterTask}, time.Minute)
		if err != nil || laterJob == nil {
			t.Fatalf("claim watch-later task: %v %v", laterJob, err)
		}
		laterSource, err := db.ScanSource(ctx, WatchLaterKind, laterID)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			if err := db.SaveSourceVideo(ctx, *laterJob, WatchLaterKind, laterSource, item, video, video.Pages); err != nil {
				t.Fatal(err)
			}
		}
		known, err = db.SyncedSourceVideos(ctx, WatchLaterKind, laterID)
		if err != nil || len(known) != 1 || known[video.BVID] != item.FavoritedAt {
			t.Fatalf("watch-later identity conflicts with the same favorite video: %v %v", known, err)
		}
		collectionID, err := db.CreateCollection(ctx, "legacy collection", "legacy/collection", CollectionOptions{
			Ref: bilibili.CollectionRef{MID: 42, SID: 789, Type: bilibili.CollectionSeries},
		}, FavoriteOptions{})
		if err != nil {
			t.Fatal(err)
		}
		collectionSource, err := db.ScanSource(ctx, CollectionKind, collectionID)
		if err != nil || collectionSource.Collection.Type != bilibili.CollectionSeries {
			t.Fatalf("read legacy collection identity: %+v (%v)", collectionSource, err)
		}
		collectionJob, err := db.ClaimTask(ctx, []string{SyncCollectionTask}, time.Minute)
		if err != nil || collectionJob == nil {
			t.Fatalf("claim migrated collection task: %v %v", collectionJob, err)
		}
		if err := db.SaveSourceVideo(ctx, *collectionJob, CollectionKind, collectionSource, item, video, video.Pages); err != nil {
			t.Fatal(err)
		}
		known, err = db.SyncedSourceVideos(ctx, CollectionKind, collectionID)
		if err != nil || len(known) != 1 || known[video.BVID] != item.FavoritedAt {
			t.Fatalf("legacy collection video identity: %v %v", known, err)
		}
		uploadID, err := db.CreateSubmission(ctx, "legacy uploader", "legacy/uploads", SubmissionOptions{
			UID: 42, Selected: []string{video.BVID},
		}, FavoriteOptions{})
		if err != nil {
			t.Fatal(err)
		}
		uploadSource, err := db.ScanSource(ctx, SubmissionKind, uploadID)
		if err != nil || !uploadSource.Submission.Selected[video.BVID] ||
			time.Since(time.Unix(uploadSource.Submission.CreatedAt, 0)).Abs() > time.Minute {
			t.Fatalf("read legacy upload selection and creation date: %+v (%v)", uploadSource, err)
		}
		uploadJob, err := db.ClaimTask(ctx, []string{SyncSubmissionTask}, time.Minute)
		if err != nil || uploadJob == nil {
			t.Fatalf("claim migrated upload task: %v %v", uploadJob, err)
		}
		if err := db.SaveSourceVideo(ctx, *uploadJob, SubmissionKind, uploadSource, item, video, video.Pages); err != nil {
			t.Fatal(err)
		}
		known, err = db.SyncedSourceVideos(ctx, SubmissionKind, uploadID)
		if err != nil || len(known) != 1 || known[video.BVID] != item.FavoritedAt {
			t.Fatalf("legacy upload video identity: %v %v", known, err)
		}

		var chapterSourceID int32
		if err := db.SQL.QueryRow("SELECT p.id FROM page p JOIN video v ON p.video_id=v.id WHERE v.submission_id=?", uploadID).Scan(&chapterSourceID); err != nil {
			t.Fatal(err)
		}
		chapterSource, err := db.DownloadPage(ctx, chapterSourceID)
		if err != nil {
			t.Fatal(err)
		}
		chapters := []DownloadChapter{
			{Title: "legacy one", Path: "legacy/uploads/one.mp4", StartMS: 0, EndMS: 1500},
			{Title: "legacy two", Path: "legacy/uploads/two.mp4", StartMS: 1500, EndMS: 3000},
		}
		if err := db.RecordPageChapters(ctx, *uploadJob, chapterSource, chapters, 100, func() error { return nil }); err != nil {
			t.Fatal(err)
		}
		split, err := db.GetVideo(ctx, chapterSource.VideoID)
		if err != nil || len(split.Pages) != 2 || split.Pages[1].Name != "legacy two" || split.Pages[1].Path == nil {
			t.Fatalf("legacy chapters: %+v (%v)", split, err)
		}

		seriesID, err := db.CreateBangumi(ctx, "legacy series", "legacy/series", EpisodeSourceOptions{SeasonID: "101"}, FavoriteOptions{})
		if err != nil {
			t.Fatal(err)
		}
		seriesJob, err := db.ClaimTask(ctx, []string{SyncBangumiTask}, time.Minute)
		if err != nil || seriesJob == nil {
			t.Fatalf("claim migrated series scan: %v %v", seriesJob, err)
		}
		episode := bilibili.Episode{ID: "9001", BVID: video.BVID, CID: 87, Title: "episode", Published: 1796000000, Season: 1}
		for i := 0; i < 2; i++ {
			if err := db.SaveEpisode(ctx, *seriesJob, BangumiKind, seriesID, episode); err != nil {
				t.Fatal(err)
			}
		}
		var episodes int
		if err := db.SQL.QueryRow("SELECT count(*) FROM video WHERE source_id=? AND source_type=1 AND ep_id=?", seriesID, episode.ID).Scan(&episodes); err != nil || episodes != 1 {
			t.Fatalf("legacy episode identity: %d (%v)", episodes, err)
		}

		courseID, err := db.CreatePugv(ctx, "legacy course", "legacy/course", "101", nil, FavoriteOptions{})
		if err != nil {
			t.Fatal(err)
		}
		courseJob, err := db.ClaimTask(ctx, []string{SyncPugvTask}, time.Minute)
		if err != nil || courseJob == nil {
			t.Fatalf("claim migrated course scan: %v %v", courseJob, err)
		}
		lesson := bilibili.Episode{ID: episode.ID, BVID: "av97", CID: 89, Title: "legacy lesson", UpperName: "Teacher", Published: 1796000000}
		if err := db.SaveEpisode(ctx, *courseJob, PugvKind, courseID, lesson); err != nil {
			t.Fatal(err)
		}
		var lessonPageID int32
		if err := db.SQL.QueryRow("SELECT p.id FROM page p JOIN video v ON v.id=p.video_id WHERE v.source_id=? AND v.source_type=2 AND v.ep_id=?",
			courseID, lesson.ID).Scan(&lessonPageID); err != nil {
			t.Fatal(err)
		}
		lessonPage, err := db.DownloadPage(ctx, lessonPageID)
		if err != nil || lessonPage.CID != lesson.CID || lessonPage.Folder != "legacy/course" || lessonPage.EpisodeType != PugvKind.EpisodeType() {
			t.Fatalf("migrated course page: %+v (%v)", lessonPage, err)
		}

		info, err := db.GetVideo(ctx, 11)
		if err != nil || len(info.Pages) != 1 || info.Pages[0].Path == nil || *info.Pages[0].Path != "legacy/downloaded.mp4" {
			t.Fatalf("lost existing video link: %+v %v", info, err)
		}
		var history string
		if err := db.SQL.QueryRow("SELECT history FROM ai_history WHERE id=7").Scan(&history); err != nil || history != "fixture AI history" {
			t.Fatalf("lost compatibility history: %v", err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMigrationRejectsUnrecognizedHistory(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	source := filepath.Join(dir, "unknown.sqlite")
	makeHEIFixture(t, source, 70)
	db, err := openSQL(source, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE seaql_migrations SET version='unknown' WHERE rowid=1"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	backup, output := filepath.Join(dir, "backup.sqlite"), filepath.Join(dir, "biligo.sqlite")
	if _, err := MigrateHEICopy(ctx, source, backup, output); err == nil {
		t.Fatal("unknown history migrated")
	}
	for _, path := range []string{backup, output} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("unknown source created an artifact: %v", err)
		}
	}
}

func TestMigrationPreservesBackupWhenLegacyWriteShapeDiffers(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	source, backup, output := filepath.Join(dir, "hei.sqlite"), filepath.Join(dir, "backup.sqlite"), filepath.Join(dir, "biligo.sqlite")
	makeHEIFixture(t, source, 72)
	db, err := openSQL(source, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DROP INDEX idx_video_unique"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateHEICopy(ctx, source, backup, output); err == nil {
		t.Fatal("incompatible video identity was migrated")
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("incompatible output was published: %v", err)
	}
	report, err := InspectDatabase(ctx, backup)
	if err != nil || !report.IntegrityOK || report.Kind != "hei" || report.Counts["video"] != 1 {
		t.Fatalf("verified backup missing after an incompatible schema: %+v %v", report, err)
	}
}
