package database

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestCatalogMigrationReopensAndQueuesAtomically(t *testing.T) {
	ctx := context.Background()
	original, path := newQueueDB(t)
	if err := original.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if err := original.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if db.ReadOnly {
		t.Fatal("catalog migration reopened read-only")
	}
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`CREATE TRIGGER reject_scan BEFORE INSERT ON task_queue
		WHEN NEW.task_type='sync_favorite' BEGIN SELECT RAISE(ABORT,'fixture failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateFavorite(ctx, 42, "fixture", "favorites", FavoriteOptions{}); err == nil {
		t.Fatal("add unexpectedly succeeded when enqueue was rejected")
	}
	if _, err := db.SQL.Exec("DROP TRIGGER reject_scan"); err != nil {
		t.Fatal(err)
	}
	favorite, err := db.CreateFavorite(ctx, 42, "fixture", "favorites", FavoriteOptions{})
	if err != nil || favorite == 0 {
		t.Fatalf("failed enqueue should roll back source creation: %d %v", favorite, err)
	}
	if _, err := db.CreateFavorite(ctx, 42, "duplicate", "favorites", FavoriteOptions{}); !errors.Is(err, ErrFavoriteExists) {
		t.Fatalf("duplicate source: %v", err)
	}
}

func TestPlayStreamCacheExpires(t *testing.T) {
	ctx := context.Background()
	db, _ := newQueueDB(t)
	defer db.Close()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"success": true, "video_streams": []any{map[string]any{"url": "https://upos-sz-mirrorcos.bilivideo.com/v"}}}
	if err := db.SavePlayStreamCache(ctx, 17, want); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if hit, err := db.PlayStreamCache(ctx, 17, time.Minute, &got); err != nil || !hit {
		t.Fatalf("fresh cache: hit=%v err=%v", hit, err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cached payload mismatch: got=%v want=%v", got, want)
	}
	if _, err := db.SQL.ExecContext(ctx, `UPDATE biligo_page_play_stream_cache SET updated_at=? WHERE page_id=17`, time.Now().Add(-2*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if hit, err := db.PlayStreamCache(ctx, 17, 45*time.Minute, &got); err != nil || hit {
		t.Fatalf("expired cache: hit=%v err=%v", hit, err)
	}
}
