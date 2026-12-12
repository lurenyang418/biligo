package database

import (
	"context"
	"reflect"
	"testing"
)

func TestListVideoSourcesUnifiedV2(t *testing.T) {
	ctx := context.Background()
	db, _ := newQueueDB(t)
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO source(kind,external_key,name,path,enabled,latest_row_at,blacklist_keywords,download_ai_subtitle,ai_subtitle_language,filter_option,meta_json) VALUES
			('collection','77:99:1','合集','col',1,'2026-10-20 12:34:56','[]',1,'zh-CN','{"video_max_quality":"Quality1080p","video_min_quality":"Quality360p","audio_max_quality":"QualityHiRES","audio_min_quality":"Quality64k","codecs":["HEV"],"no_dolby_video":false,"no_dolby_audio":false,"no_hdr":false,"no_hires":false}','{"s_id":99,"m_id":77,"collection_type":1}'),
			('favorite','9007199254740993','收藏','fav',1,'1970-01-01 00:00:00',NULL,0,'zh-CN','invalid-json','{"f_id":9007199254740993}'),
			('submission','888','投稿者','sub',1,'',NULL,0,'zh-CN',NULL,'{"upper_id":888,"use_dynamic_api":false}'),
			('watch_later','default','稍后再看','wl',1,'',NULL,0,'zh-CN',NULL,'{}'),
			('bangumi','123','番剧','bg',1,'',NULL,0,'zh-CN',NULL,'{"season_id":"123","media_id":"m1","selected_seasons":["123","456"],"download_all_seasons":false}'),
			('pugv','321','课程','pg',1,'',NULL,0,'zh-CN',NULL,'{"season_id":"321"}');
		UPDATE source SET whitelist_keywords='["保留"]' WHERE kind='favorite';
	`); err != nil {
		t.Fatal(err)
	}

	got, err := db.ListVideoSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for kind, items := range map[string][]VideoSource{
		"collection": got.Collection, "favorite": got.Favorite, "submission": got.Submission,
		"watch_later": got.WatchLater, "bangumi": got.Bangumi, "pugv": got.Pugv,
	} {
		if len(items) != 1 {
			t.Fatalf("%s count = %d, want 1", kind, len(items))
		}
	}
	collection := got.Collection[0]
	if collection.CollectionType != "series" || collection.CollectionID == nil || *collection.CollectionID != 99 ||
		collection.CollectionUpperID == nil || *collection.CollectionUpperID != 77 ||
		collection.LatestRowAt != "2026-10-20 12:34:56" || collection.BlacklistKeywords == nil ||
		len(*collection.BlacklistKeywords) != 0 || !collection.DownloadAISubtitle ||
		collection.FilterOption == nil || !reflect.DeepEqual(collection.FilterOption.Codecs, []string{"HEV"}) {
		t.Fatalf("unexpected collection: %+v", collection)
	}
	favorite := got.Favorite[0]
	if favorite.FavoriteID == nil || *favorite.FavoriteID != 9007199254740993 || favorite.LatestRowAt != "" ||
		favorite.FilterOption != nil || favorite.WhitelistKeywords == nil ||
		!reflect.DeepEqual(*favorite.WhitelistKeywords, []string{"保留"}) {
		t.Fatalf("unexpected favorite: %+v", favorite)
	}
	if submission := got.Submission[0]; submission.Name != "投稿者" || submission.UpperID == nil ||
		*submission.UpperID != 888 || submission.UseDynamicAPI == nil || *submission.UseDynamicAPI {
		t.Fatalf("unexpected submission: %+v", submission)
	}
	if got.WatchLater[0].Name != "稍后再看" {
		t.Fatalf("unexpected watch later source: %+v", got.WatchLater[0])
	}
	if bangumi := got.Bangumi[0]; bangumi.SeasonID == nil || *bangumi.SeasonID != "123" ||
		bangumi.SelectedSeasons == nil || !reflect.DeepEqual(*bangumi.SelectedSeasons, []string{"123", "456"}) {
		t.Fatalf("unexpected bangumi: %+v", bangumi)
	}
	if pugv := got.Pugv[0]; pugv.SeasonID == nil || *pugv.SeasonID != "321" || pugv.SelectedSeasons != nil || pugv.MediaID != nil {
		t.Fatalf("unexpected course: %+v", pugv)
	}
}
