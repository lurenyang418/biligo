package task

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"
)

func BenchmarkFavoriteSyncFixture(b *testing.B) {
	const videos, pageSize = 500, 20
	pages := make([]string, videos/pageSize)
	details := make(map[string]string, videos)
	for index := range pages {
		var items []string
		for item := 1; item <= pageSize; item++ {
			id := index*pageSize + item
			bvid := fmt.Sprintf("BV%010d", id)
			items = append(items, fmt.Sprintf(`{"type":2,"bvid":%q,"title":"fixture","fav_time":%d}`, bvid, 1800000000-id))
			details[bvid] = fmt.Sprintf(`{"code":0,"data":{"aid":%d,"bvid":%q,"title":"fixture","owner":{"name":"author"},"pages":[{"cid":%d,"page":1,"part":"fixture"}]}}`, id, bvid, id)
		}
		pages[index] = fmt.Sprintf(`{"code":0,"data":{"has_more":%t,"medias":[%s]}}`, index < len(pages)-1, strings.Join(items, ","))
	}
	client := bilibili.New(taskHTTPFixture(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Path {
		case "/x/v3/fav/resource/list":
			number, err := strconv.Atoi(req.URL.Query().Get("pn"))
			if err == nil && number >= 1 && number <= len(pages) {
				body = pages[number-1]
			}
		case "/x/web-interface/view":
			body = details[req.URL.Query().Get("bvid")]
		}
		if body == "" {
			return nil, fmt.Errorf("unexpected fixture request to %s", req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	ctx := b.Context()
	kinds := []string{database.SyncFavoriteTask}
	b.ReportAllocs()
	for b.Loop() {
		b.StopTimer()
		db, err := database.Open(ctx, filepath.Join(b.TempDir(), "load.sqlite"))
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { _ = db.Close() })
		if _, err := db.InitializeEmptyDatabase(ctx); err != nil {
			b.Fatal(err)
		}
		if err := db.InitializeTaskQueue(ctx); err != nil {
			b.Fatal(err)
		}
		if err := db.InitializeCatalog(ctx); err != nil {
			b.Fatal(err)
		}
		if _, err := db.CreateFavorite(ctx, 42, "fixture", "favorite", database.FavoriteOptions{}); err != nil {
			b.Fatal(err)
		}
		job, err := db.ClaimTask(ctx, kinds, time.Minute)
		if err != nil || job == nil {
			b.Fatalf("claim scan: %+v (%v)", job, err)
		}
		handler := SourceSyncHandler(db, client, database.FavoriteKind, false)

		b.StartTimer()
		if err := handler(ctx, *job, func(done, total int64) error {
			return db.UpdateTaskProgress(ctx, *job, done, total)
		}); err != nil {
			b.Fatal(err)
		}
		b.StopTimer()

		var rows, parts int
		if err := db.SQL.QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM video),(SELECT COUNT(*) FROM page)").Scan(&rows, &parts); err != nil ||
			rows != videos || parts != videos {
			b.Fatalf("stored videos=%d pages=%d (%v)", rows, parts, err)
		}
		if err := db.FinishTask(ctx, *job, true, false, "", 0); err != nil {
			b.Fatal(err)
		}
		if err := db.Close(); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
	}
	b.ReportMetric(float64(videos*b.N)/b.Elapsed().Seconds(), "videos/s")
}
