package database

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func openVideoFixture(t *testing.T, showDeleted bool) *DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hei.sqlite")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	for _, name := range []string{"video_sources.sql", "videos.sql"} {
		body, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := raw.Exec(string(body)); err != nil {
			t.Fatal(err)
		}
	}
	if showDeleted {
		if _, err := raw.Exec("INSERT INTO config_items VALUES ('scan_deleted_videos','true')"); err != nil {
			t.Fatal(err)
		}
	}
	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if !db.ReadOnly {
		t.Fatal("hei fixture must open read-only")
	}
	return db
}

func videoPtr[T any](value T) *T { return &value }

func TestListVideosFromHeiFixture(t *testing.T) {
	db := openVideoFixture(t, false)
	for _, tc := range []struct {
		name  string
		query VideoListQuery
		want  []int32
		total int64
	}{
		{"default", VideoListQuery{}, []int32{8, 7, 5, 3, 1}, 5},
		{"selected collection hides paid videos", VideoListQuery{Collection: videoPtr(int32(9))}, []int32{7}, 1},
		{"favorite keeps its paid videos", VideoListQuery{Favorite: videoPtr(int32(1))}, []int32{7, 1}, 2},
		{"multiple source filters", VideoListQuery{Collection: videoPtr(int32(9)), Favorite: videoPtr(int32(1))}, []int32{7}, 1},
		{"episode filter takes priority", VideoListQuery{Bangumi: videoPtr(int32(9)), Pugv: videoPtr(int32(5)), Collection: videoPtr(int32(9))}, []int32{8}, 1},
		{"course filter honors paid setting", VideoListQuery{Pugv: videoPtr(int32(5))}, []int32{}, 0},
		{"look up path", VideoListQuery{Query: videoPtr("needle")}, []int32{3}, 1},
		{"legacy wildcard", VideoListQuery{Query: videoPtr("a_ph%")}, []int32{1}, 1},
		{"failed", VideoListQuery{ShowFailedOnly: true}, []int32{3}, 1},
		{"resolution uses same page for bounds", VideoListQuery{Resolution: videoPtr(uint32(1080))}, []int32{5, 1}, 2},
		{"explicit bounds override resolution", VideoListQuery{Resolution: videoPtr(uint32(1080)), MinHeight: videoPtr(uint32(705)), MaxHeight: videoPtr(uint32(800))}, []int32{7}, 1},
		{"both bounds must match one page", VideoListQuery{MinHeight: videoPtr(uint32(725)), MaxHeight: videoPtr(uint32(790))}, []int32{}, 0},
		{"size descending with ID tie", VideoListQuery{SortBy: "file_size", Page: videoPtr(uint64(1)), PageSize: videoPtr(uint64(2))}, []int32{7, 1}, 5},
		{"size ascending with ID tie", VideoListQuery{SortBy: "file_size", SortOrder: "asc"}, []int32{3, 1, 7, 5, 8}, 5},
		{"charge ascending", VideoListQuery{SortBy: "is_charge_video", SortOrder: "asc"}, []int32{7, 3, 8, 5, 1}, 5},
		{"partial pagination defaults", VideoListQuery{PageSize: videoPtr(uint64(1))}, []int32{8, 7, 5, 3, 1}, 5},
		{"beyond end keeps total", VideoListQuery{Page: videoPtr(uint64(99)), PageSize: videoPtr(uint64(2))}, []int32{}, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := db.ListVideos(context.Background(), tc.query)
			if err != nil {
				t.Fatal(err)
			}
			ids := make([]int32, 0, len(got.Videos))
			for _, video := range got.Videos {
				ids = append(ids, video.ID)
				if video.ID == 3 && (video.Name != "Local Title" || video.SkipReason == nil ||
					*video.SkipReason != "height" || video.DownloadStatus != [5]uint32{7, 3, 0, 0, 0}) {
					t.Fatalf("legacy video fields not preserved: %+v", video)
				}
			}
			if !slices.Equal(ids, tc.want) || got.TotalCount != tc.total || got.Videos == nil {
				t.Fatalf("got ids %v and total %d, want %v and %d", ids, got.TotalCount, tc.want, tc.total)
			}
		})
	}
}

func TestListVideosRespectsScanDeletedSetting(t *testing.T) {
	db := openVideoFixture(t, true)
	got, err := db.ListVideos(context.Background(), VideoListQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if got.TotalCount != 6 || got.Videos[2].ID != 6 {
		t.Fatalf("expected deleted video in result: %+v", got)
	}
}

func TestVideoDetailFromHeiFixture(t *testing.T) {
	db := openVideoFixture(t, false)
	ctx := context.Background()
	course, err := db.GetVideo(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}
	// hei labels both episodic source types as bangumi in the detail response.
	if course.Source == nil || course.Source.Type != "bangumi" || course.Source.Name != "课程" ||
		!course.Source.SplitChapters || !course.Source.GenerateImagePostVideo {
		t.Fatalf("unexpected course source tag: %+v", course.Source)
	}
	if len(course.Pages) != 2 || course.Pages[0].PID != 1 || course.Pages[1].PID != 2 {
		t.Fatalf("unexpected course pages: %+v", course.Pages)
	}
	page := course.Pages[0]
	if page.DownloadStatus != [5]uint32{7, 0, 0, 0, 0} || page.DanmakuCIDSnapshot == nil || *page.DanmakuCIDSnapshot != 780 ||
		page.DanmakuLastSyncedAt == nil || page.DanmakuLastWriteCount != 100 || page.DanmakuSyncGeneration != 3 {
		t.Fatalf("unexpected page data: %+v", page)
	}
	deletedSource, err := db.GetVideo(ctx, 8)
	if err != nil || deletedSource.Source == nil || deletedSource.Source.Name != "已删除番剧源 #9" {
		t.Fatalf("unexpected deleted source: %+v, %v", deletedSource.Source, err)
	}
	multipleSources, err := db.GetVideo(ctx, 1)
	if err != nil || multipleSources.Source == nil || multipleSources.Source.Type != "collection" {
		t.Fatalf("unexpected multiple-source priority: %+v, %v", multipleSources.Source, err)
	}
	fallback, err := db.GetVideo(ctx, 3)
	if err != nil || fallback.Video.Name != "Local Title" || fallback.Source != nil {
		t.Fatalf("unexpected local title fallback: %+v, %v", fallback, err)
	}
}
