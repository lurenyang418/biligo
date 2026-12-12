package database

import (
	"context"
	"slices"
	"testing"
)

func openVideoFixture(t *testing.T, showDeleted bool) *DB {
	t.Helper()
	ctx := context.Background()
	db, _ := newQueueDB(t)
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO source(id,kind,external_key,name,path,enabled,download_charge_videos,meta_json) VALUES
			(1,'favorite','10','收藏','fav',1,1,'{"f_id":10}'),
			(2,'collection','77:99:1','合集','col',1,0,'{"s_id":99,"m_id":77,"collection_type":1}'),
			(4,'bangumi','123','番剧','bg',1,0,'{"season_id":"123"}'),
			(5,'pugv','321','课程','pg',1,0,'{"season_id":"321"}'),
			(9,'bangumi','999','番剧2','bg2',1,1,'{"season_id":"999"}');
		INSERT INTO video(id,source_id,bvid,name,path,total_file_size_bytes,is_charge_video,deleted,valid,download_status,skip_reason) VALUES
			(1,1,'BV1','alpha','/alpha',10,1,0,1,0,NULL),
			(2,2,'BV2','beta','/beta',20,1,0,1,0,NULL),
			(3,NULL,'BV3','已失效视频','/needle',NULL,0,0,0,2147483679,'height'),
			(4,4,'BV4','season','/season',20,1,0,1,0,NULL),
			(5,5,'BV5','course','/course',20,0,0,1,0,NULL),
			(6,NULL,'BV6','deleted','/deleted',50,0,1,1,0,NULL),
			(7,2,'BV7','free','/free',10,0,0,1,0,NULL),
			(8,9,'BV8','standalone','/standalone',30,1,0,1,0,NULL);
		INSERT INTO page(id,video_id,pid,name,path,height) VALUES
			(1,1,1,'',NULL,1078),(2,7,1,'',NULL,720),
			(3,3,1,'失效视频','/media/Local Title.mp4',360),(4,3,2,'Later',NULL,480),
			(5,5,1,'',NULL,700),(6,5,2,'',NULL,1100);
		UPDATE page SET cid=780 WHERE video_id=5;
		UPDATE page SET download_status=7, danmaku_last_synced_at='2026-12-01 00:00:00',
			danmaku_sync_generation=3, danmaku_cid_snapshot=780, danmaku_last_write_count=100 WHERE id=5;
	`); err != nil {
		t.Fatal(err)
	}
	if showDeleted {
		if _, err := db.SQL.ExecContext(ctx, "INSERT INTO config_items(key_name,value_json) VALUES ('scan_deleted_videos','true')"); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func videoPtr[T any](value T) *T { return &value }

func TestListVideosUnifiedV2(t *testing.T) {
	db := openVideoFixture(t, false)
	for _, tc := range []struct {
		name  string
		query VideoListQuery
		want  []int32
		total int64
	}{
		{"default", VideoListQuery{}, []int32{8, 7, 5, 3, 1}, 5},
		{"selected collection hides paid videos", VideoListQuery{Collection: videoPtr(int32(2))}, []int32{7}, 1},
		{"favorite keeps its paid videos", VideoListQuery{Favorite: videoPtr(int32(1))}, []int32{1}, 1},
		{"bangumi filter", VideoListQuery{Bangumi: videoPtr(int32(9))}, []int32{8}, 1},
		{"pugv filter", VideoListQuery{Pugv: videoPtr(int32(5))}, []int32{5}, 1},
		{"look up path", VideoListQuery{Query: videoPtr("needle")}, []int32{3}, 1},
		{"wildcard", VideoListQuery{Query: videoPtr("a_ph%")}, []int32{1}, 1},
		{"failed", VideoListQuery{ShowFailedOnly: true}, []int32{3}, 1},
		{"resolution uses same page for bounds", VideoListQuery{Resolution: videoPtr(uint32(1080))}, []int32{5, 1}, 2},
		{"explicit bounds override resolution", VideoListQuery{Resolution: videoPtr(uint32(1080)), MinHeight: videoPtr(uint32(705)), MaxHeight: videoPtr(uint32(800))}, []int32{7}, 1},
		{"both bounds must match one page", VideoListQuery{MinHeight: videoPtr(uint32(725)), MaxHeight: videoPtr(uint32(790))}, []int32{}, 0},
		{"size descending with ID tie", VideoListQuery{SortBy: "file_size", Page: videoPtr(uint64(1)), PageSize: videoPtr(uint64(2))}, []int32{7, 1}, 5},
		{"size ascending with ID tie", VideoListQuery{SortBy: "file_size", SortOrder: "asc"}, []int32{3, 1, 7, 5, 8}, 5},
		{"charge ascending", VideoListQuery{SortBy: "is_charge_video", SortOrder: "asc"}, []int32{7, 5, 3, 8, 1}, 5},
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
					t.Fatalf("video fields not preserved: %+v", video)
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

func TestVideoDetailUnifiedV2(t *testing.T) {
	db := openVideoFixture(t, false)
	ctx := context.Background()
	course, err := db.GetVideo(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}
	if course.Source == nil || course.Source.Type != "pugv" || course.Source.Name != "课程" || !course.Source.GenerateImagePostVideo {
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
	fallback, err := db.GetVideo(ctx, 3)
	if err != nil || fallback.Video.Name != "Local Title" || fallback.Source != nil {
		t.Fatalf("unexpected local title fallback: %+v, %v", fallback, err)
	}
}
