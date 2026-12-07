package database

import (
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestRuntimeSettingsDriveSchedulingAndBatchUpdatesAreAtomic(t *testing.T) {
	db, _ := newQueueDB(t)
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, "INSERT INTO favorite(f_id,enabled) VALUES(123,1)"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := db.SaveSettings(ctx, map[string]json.RawMessage{
		"interval": json.RawMessage("0"), "scan_deleted_videos": json.RawMessage("true"),
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := db.ScheduleConfiguredSourceScans(ctx, now, time.Minute, false, false); n != 0 || err != nil {
		t.Fatalf("automatic scan should be disabled: %d (%v)", n, err)
	}
	if n, err := db.ScheduleConfiguredSourceScans(ctx, now, time.Minute, false, true); n != 1 || err != nil {
		t.Fatalf("manual scan should still be enabled: %d (%v)", n, err)
	}
	if interval, err := db.ScanInterval(ctx, time.Minute, true); interval != time.Minute || err != nil {
		t.Fatalf("environment override: %v (%v)", interval, err)
	}
	if _, err := db.SaveSettings(ctx, map[string]json.RawMessage{
		"interval": json.RawMessage("42"), "scan_deleted_videos": json.RawMessage(`"false"`),
	}); !errors.Is(err, ErrSettingValue) {
		t.Fatalf("invalid batch: %v", err)
	}
	if interval, err := db.ScanInterval(ctx, time.Minute, false); interval != 0 || err != nil {
		t.Fatalf("failed batch changed stored interval: %v (%v)", interval, err)
	}
	if _, err := db.SetInitialAuthToken(ctx, "secret-fixture"); err != nil {
		t.Fatal(err)
	}
	history, err := db.SettingHistory(ctx, "", 10)
	if err != nil || len(history) != 3 {
		t.Fatalf("history: %+v (%v)", history, err)
	}
	for _, change := range history {
		if change.Key == "auth_token" && change.New != `"[redacted]"` {
			t.Fatal("configuration history exposed the authentication token")
		}
	}
}

func TestGlobalStreamSettingsApplyToDownloadsUnlessSourceOverrides(t *testing.T) {
	db, _ := newQueueDB(t)
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO favorite(id,f_id,enabled) VALUES (1,41,1),(2,42,1);
		INSERT INTO video(id,bvid,name,favorite_id) VALUES (1,'global','global',1),(2,'source','source',2);
		INSERT INTO page(id,video_id,pid,cid) VALUES(1,1,1,42),(2,2,1,43);
		UPDATE favorite SET filter_option='{"video_max_quality":"Quality480p","video_min_quality":"Quality360p","audio_max_quality":"QualityHiRES","audio_min_quality":"Quality64k","codecs":["AVC","HEV"],"no_dolby_video":false,"no_dolby_audio":false,"no_hdr":false,"no_hires":false}' WHERE id=2;
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SaveSettings(ctx, map[string]json.RawMessage{
		"video_max_quality": json.RawMessage(`"Quality720p"`),
		"no_hdr":            json.RawMessage("true"),
		"codecs":            json.RawMessage(`["HEV"]`),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SaveSettings(ctx, map[string]json.RawMessage{
		"video_min_quality": json.RawMessage(`"Quality1080p"`),
		"interval":          json.RawMessage("30"),
	}); !errors.Is(err, ErrSettingValue) {
		t.Fatalf("inverted quality range: %v", err)
	}
	if _, err := db.Setting(ctx, "interval"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("invalid filter patch saved other settings: %v", err)
	}

	global, err := db.DownloadPage(ctx, 1)
	if err != nil || global.Filter == nil || global.Filter.VideoMaxQuality != "Quality720p" ||
		len(global.Filter.Codecs) != 1 || global.Filter.Codecs[0] != "HEV" || !*global.Filter.NoHDR ||
		*global.Filter.NoDolbyAudio || *global.Filter.NoHiRes {
		t.Fatalf("download did not inherit merged global filter: %+v (%v)", global.Filter, err)
	}
	source, err := db.DownloadPage(ctx, 2)
	if err != nil || source.Filter == nil || source.Filter.VideoMaxQuality != "Quality480p" {
		t.Fatalf("source filter did not override global filter: %+v (%v)", source.Filter, err)
	}
}
