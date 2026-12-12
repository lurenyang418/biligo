package database

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestDownloadSettingsUseLegacyFallbackAndValidateOverrides(t *testing.T) {
	ctx := t.Context()
	db, _ := newQueueDB(t)
	defer db.Close()
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO config_items VALUES
		('concurrent_limit','{"video":3,"page":2,"download":{"enable":false,"concurrency":7,"use_aria2":true}}',CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	settings, err := db.DownloadSettings(ctx)
	if err != nil || !settings.ParallelConfigured || settings.Parallel || settings.Threads != 7 || settings.Workers() != 1 ||
		settings.Videos != 3 || settings.Pages != 2 {
		t.Fatalf("legacy download settings: %+v %v", settings, err)
	}
	if _, err := db.SaveSettings(ctx, map[string]json.RawMessage{
		parallelEnabledKey: json.RawMessage("true"), parallelThreadsKey: json.RawMessage("8"),
		downloadVideosKey: json.RawMessage("1"), downloadPagesKey: json.RawMessage("4"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SaveSettings(ctx, map[string]json.RawMessage{
		parallelThreadsKey: json.RawMessage("33"),
	}); !errors.Is(err, ErrSettingValue) {
		t.Fatalf("invalid worker count: %v", err)
	}
	settings, err = db.DownloadSettings(ctx)
	if err != nil || !settings.Parallel || settings.Workers() != 8 || settings.Videos != 1 || settings.Pages != 4 {
		t.Fatalf("configured download settings: %+v %v", settings, err)
	}
}

func TestDownloadClaimsRespectGlobalAndPerVideoLimits(t *testing.T) {
	ctx := t.Context()
	db, path := newQueueDB(t)
	defer db.Close()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	other, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()

	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO source(id,kind,external_key,name,path,enabled,meta_json) VALUES(1,'favorite','14','fixture','media',1,'{"f_id":14}');
		INSERT INTO video(id,bvid,name,source_id) VALUES(1,'BV1abcdefgh2','first',1),(2,'BV1abcdefgh3','second',1);
		INSERT INTO page(id,video_id,pid,cid,name) VALUES
			(1,1,1,101,'one'),(2,1,2,102,'two'),(3,2,1,103,'three');`); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, id := range []int32{1, 2, 3} {
		job, err := db.QueuePageDownload(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, job)
	}

	set := func(key, n string) {
		t.Helper()
		if _, err := db.SaveSettings(ctx, map[string]json.RawMessage{key: json.RawMessage(n)}); err != nil {
			t.Fatal(err)
		}
	}
	claim := func(conn *DB, want string) {
		t.Helper()
		job, err := conn.ClaimTask(ctx, []string{DownloadFavoritePageTask}, time.Minute)
		if err != nil || want == "" && job != nil || want != "" && (job == nil || job.ID != want) {
			t.Fatalf("claim = %+v, %v, want %q", job, err, want)
		}
	}
	set(downloadVideosKey, "1")
	set(downloadPagesKey, "1")
	type claimResult struct {
		job *Task
		err error
	}
	results := make(chan claimResult, 2)
	start := make(chan struct{})
	for _, conn := range []*DB{db, other} {
		go func() {
			<-start
			job, err := conn.ClaimTask(ctx, []string{DownloadFavoritePageTask}, time.Minute)
			results <- claimResult{job, err}
		}()
	}
	close(start)
	claimed := 0
	for range 2 {
		result := <-results
		if result.err != nil {
			t.Fatal(result.err)
		}
		if result.job != nil {
			if result.job.ID != ids[0] {
				t.Fatalf("first eligible download was %s, want %s", result.job.ID, ids[0])
			}
			claimed++
		}
	}
	if claimed != 1 {
		t.Fatalf("simultaneous claimers acquired %d downloads with a limit of 1", claimed)
	}
	claim(other, "")
	set(downloadVideosKey, "2")
	claim(other, ids[2])
	claim(db, "")
	set(downloadPagesKey, "2")
	claim(db, ids[1])
}
