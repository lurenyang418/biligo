package database

import (
	"encoding/json"
	"sync"
	"testing"
	"time"
)

func TestGroupChapterReservationsFromTwoConnectionsKeepEpisodeSpans(t *testing.T) {
	ctx := t.Context()
	a, path := newQueueDB(t)
	if err := a.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SQL.ExecContext(ctx, `INSERT INTO collection(id,m_id,s_id,type,name,enabled,aggregate_enabled) VALUES(1,42,123,2,'Group',1,1);
		INSERT INTO video(id,bvid,name,collection_id,episode_number) VALUES(1,'BV1abcdefgh2','Earlier',1,1),(2,'BV1abcdefgh3','Later',1,2);
		INSERT INTO page(id,video_id,pid,cid) VALUES(1,1,1,44),(2,2,1,45);`); err != nil {
		t.Fatal(err)
	}
	b, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	pages := make([]DownloadPage, 2)
	jobs := make([]Task, 2)
	for i := range pages {
		id := int32(i + 1)
		page, err := a.DownloadPage(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		pages[i] = page
		if _, err := a.QueuePageDownload(ctx, id); err != nil {
			t.Fatal(err)
		}
		job, err := a.ClaimTask(ctx, []string{DownloadFavoritePageTask}, time.Minute)
		if err != nil || job == nil {
			t.Fatalf("claim: %v (%v)", job, err)
		}
		jobs[i] = *job
	}
	first := GroupChapterPlan{CID: 44, Ranges: json.RawMessage(`[{},{}]`)}
	second := GroupChapterPlan{CID: 45, Ranges: json.RawMessage(`null`)}
	var group sync.WaitGroup
	group.Go(func() {
		if err := a.ReserveGroupChapterPages(ctx, jobs[0], pages[0], map[int32]GroupChapterPlan{1: first}); err != nil {
			t.Error(err)
		}
	})
	group.Go(func() {
		if err := b.ReserveGroupChapterPages(ctx, jobs[1], pages[1], map[int32]GroupChapterPlan{1: first, 2: second}); err != nil {
			t.Error(err)
		}
	})
	group.Wait()
	for id, want := range map[int32]int{1: 1, 2: 3} {
		plan, err := b.GroupChapterPlan(ctx, pages[id-1])
		if err != nil || plan.First != want {
			t.Fatalf("page %d first = %d, want %d (%v)", id, plan.First, want, err)
		}
	}
}
