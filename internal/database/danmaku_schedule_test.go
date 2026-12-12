package database

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestScheduledDanmakuUsesAgeAndPreservesManualRefresh(t *testing.T) {
	ctx := t.Context()
	db, _ := newQueueDB(t)
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO source(id,kind,external_key,name,enabled,download_danmaku,audio_only,audio_only_m4a_only) VALUES
			(1,'favorite','100','active',1,1,0,0),(2,'favorite','200','disabled',0,1,0,0),(3,'favorite','300','m4a',1,1,1,1);
		INSERT INTO video(id,bvid,name,source_id,pubtime,created_at) VALUES
			(1,'BV1abcdefgh1','fresh but due',1,datetime('now','-1 day'),datetime('now','-1 day')),
			(2,'BV1abcdefgh2','change stage',1,datetime('now','-6 days'),datetime('now','-6 days')),
			(3,'BV1abcdefgh3','old legacy baseline',1,datetime('now','-200 days'),datetime('now','-199 days')),
			(4,'BV1abcdefgh4','refresh once before freezing',1,datetime('now','-200 days'),datetime('now','-199 days')),
			(5,'BV1abcdefgh5','wait out cold interval',1,datetime('now','-200 days'),datetime('now','-199 days')),
			(6,'BV1abcdefgh6','disabled source',2,datetime('now','-6 days'),datetime('now','-6 days')),
			(7,'BV1abcdefgh7','m4a only',3,datetime('now','-6 days'),datetime('now','-6 days')),
			(8,'BV1abcdefgh8','danmaku incomplete',1,datetime('now','-6 days'),datetime('now','-6 days'));
		INSERT INTO page(id,video_id,pid,cid,path,download_status,danmaku_sync_generation,danmaku_last_synced_at)
			SELECT id,id,1,42,id||'.mp4',CASE WHEN id=8 THEN 56 ELSE 3640 END,
				CASE WHEN id IN (4,5) THEN 3 WHEN id=3 THEN 0 ELSE 1 END,
				CASE WHEN id=3 THEN NULL WHEN id=4 THEN datetime('now','-31 days') WHEN id=1 THEN datetime('now','-7 hours')
					ELSE datetime('now','-1 hour') END FROM video;`); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	queue := func(want int) {
		t.Helper()
		got, err := db.QueueScheduledDanmaku(ctx, now)
		if err != nil || got != want {
			t.Fatalf("queued %d, want %d (%v)", got, want, err)
		}
	}
	queue(0)
	policy := func(enabled bool) {
		t.Helper()
		value, _ := json.Marshal(enabled)
		if _, err := db.SaveSettings(ctx, map[string]json.RawMessage{"danmaku_update_enabled": value}); err != nil {
			t.Fatal(err)
		}
	}
	policy(true)
	if err := db.SetTasksPaused(ctx, true); err != nil {
		t.Fatal(err)
	}
	queue(0)
	if err := db.SetTasksPaused(ctx, false); err != nil {
		t.Fatal(err)
	}
	queue(3)
	queue(0)
	checkGeneration := func(id, want int) {
		t.Helper()
		var generation int
		if err := db.SQL.QueryRowContext(ctx, "SELECT danmaku_sync_generation FROM page WHERE id=?", id).Scan(&generation); err != nil || generation != want {
			t.Fatalf("page %d generation = %d, want %d (%v)", id, generation, want, err)
		}
	}
	checkGeneration(3, danmakuFrozen)
	if _, err := db.QueueDanmaku(ctx, 2, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []DanmakuPayload{{PageID: 2}, {PageID: 1, Scheduled: true}, {PageID: 4, Scheduled: true}} {
		job, err := db.ClaimTask(ctx, []string{RefreshDanmakuTask}, time.Minute)
		if err != nil || job == nil {
			t.Fatalf("claim: %v (%v)", job, err)
		}
		var payload DanmakuPayload
		if err := json.Unmarshal(job.Payload, &payload); err != nil || payload != want {
			t.Fatalf("payload = %+v, want %+v (%v)", payload, want, err)
		}
		page, err := db.DanmakuPage(ctx, payload.PageID)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.RecordDanmaku(ctx, *job, page, page.CID, 1, func() error { return nil }); err != nil {
			t.Fatal(err)
		}
		if err := db.FinishTask(ctx, *job, true, false, "", 0); err != nil {
			t.Fatal(err)
		}
	}
	checkGeneration(1, danmakuFresh)
	checkGeneration(2, danmakuMature)
	checkGeneration(4, danmakuFrozen)
	queue(0)
	if _, err := db.SQL.ExecContext(ctx, "UPDATE page SET danmaku_last_synced_at=datetime('now','-7 hours') WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	queue(1)
	stale, err := db.ClaimTask(ctx, []string{RefreshDanmakuTask}, time.Minute)
	if err != nil || stale == nil {
		t.Fatalf("claim automatic refresh: %v (%v)", stale, err)
	}
	policy(false)
	if allowed, err := db.ScheduledDanmakuAllowed(ctx, 1); err != nil || allowed {
		t.Fatalf("disabled policy allowed scheduled work: %t (%v)", allowed, err)
	}
	if _, err := db.QueueDanmaku(ctx, 1, false); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateTaskProgress(ctx, *stale, 0, 1); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("scheduled worker retained its lease: %v", err)
	}
	manual, err := db.ClaimTask(ctx, []string{RefreshDanmakuTask}, time.Minute)
	if err != nil || manual == nil || manual.ID == stale.ID {
		t.Fatalf("claim manual refresh after disabling policy: %v (%v)", manual, err)
	}
}
