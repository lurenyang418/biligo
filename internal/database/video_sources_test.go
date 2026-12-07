package database

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestListVideoSourcesFromReadOnlyHeiFixture(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "hei.sqlite")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("testdata/video_sources.sql")
	if err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	_, fixtureErr := raw.Exec(string(fixture))
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if !db.ReadOnly {
		t.Fatal("hei fixture must open read-only")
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
		collection.CollectionUpperID == nil || *collection.CollectionUpperID != 77 || !collection.CollectionAggregateEnabled ||
		collection.CollectionAggregateSeasonNumber == nil || *collection.CollectionAggregateSeasonNumber != 3 ||
		collection.LatestRowAt != "2026-10-20 12:34:56" || collection.BlacklistKeywords == nil ||
		len(*collection.BlacklistKeywords) != 0 || !collection.DownloadAISubtitle ||
		collection.FilterOption == nil || !reflect.DeepEqual(collection.FilterOption.Codecs, []string{"HEV"}) {
		t.Fatalf("unexpected collection: %+v", collection)
	}
	favorite := got.Favorite[0]
	if favorite.FavoriteID == nil || *favorite.FavoriteID != 9007199254740993 || favorite.LatestRowAt != "" ||
		favorite.KeywordFilters != nil || favorite.FilterOption != nil || favorite.WhitelistKeywords == nil ||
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
