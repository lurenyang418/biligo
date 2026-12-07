package task

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestBangumiDirectoryMetadataSharesOneShowAndPreservesUserFiles(t *testing.T) {
	db, _ := workerFixture(t)
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO video_source(id,name,path,type,enabled,season_id) VALUES(7,'番剧 & 特别篇','shows',1,1,'123');
		INSERT INTO video(id,bvid,name,source_id,source_type,season_number,ep_id,episode_number) VALUES
			(1,'BV1abcdefgh2','第一话',7,1,2,'11',NULL),(2,'BV1abcdefgh3','第二话',7,1,2,'12',7);
		INSERT INTO page(id,video_id,pid,cid,name) VALUES(1,1,1,101,'第一话'),(2,2,1,102,'第二话');`); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	library, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer library.Close()
	series := filepath.Join("shows", "bangumi-7")
	season := filepath.Join(series, "Season 02")
	if err := library.MkdirAll(season, 0o750); err != nil {
		t.Fatal(err)
	}
	oldShow := "<tvshow><title>User title</title></tvshow>"
	if err := library.WriteFile(filepath.Join(series, "tvshow.nfo"), []byte(oldShow), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := library.WriteFile(filepath.Join(series, "poster.jpg"), []byte("user artwork"), 0o640); err != nil {
		t.Fatal(err)
	}
	for id, number := range []int{1, 7} {
		page, err := db.DownloadPage(ctx, int32(id+1))
		if err != nil {
			t.Fatal(err)
		}
		meta, err := db.PageMediaMetadata(ctx, page.ID)
		if err != nil {
			t.Fatal(err)
		}
		name := "video-" + strconv.Itoa(id+1) + "-P1"
		group, err := libraryGroupForPage(ctx, db, page, meta, root, filepath.Join(season, name+".mp4"))
		if err != nil || group.SeriesDir != series || group.SeasonDir != season || group.Episode != number || group.ID != "ss123" {
			t.Fatalf("unexpected episode metadata: %+v %v", group, err)
		}
		if err := createLibraryNFO(ctx, db, nil, page, library, filepath.Join(season, name+".nfo"), "", meta, group, nil); err != nil {
			t.Fatal(err)
		}
		if page.ID == 2 {
			oldPath := filepath.Join("shows", "video-2", "original.mp4")
			older, err := libraryGroupForPage(ctx, db, page, meta, root, oldPath)
			if err != nil || older.SeriesDir != "" {
				t.Fatalf("existing media under an older layout unexpectedly claimed a series: %+v %v", older, err)
			}
		}
	}
	check := func(path, expected string) {
		t.Helper()
		if raw, err := library.ReadFile(path); err != nil || !strings.Contains(string(raw), expected) {
			t.Fatalf("%s missing %q: %s %v", path, expected, raw, err)
		}
	}
	check(filepath.Join(series, "tvshow.nfo"), oldShow)
	check(filepath.Join(series, "poster.jpg"), "user artwork")
	check(filepath.Join(season, "season.nfo"), "<seasonnumber>2</seasonnumber>")
	check(filepath.Join(season, "video-1-P1.nfo"), "<showtitle>番剧 &amp; 特别篇</showtitle>")
	check(filepath.Join(season, "video-2-P1.nfo"), "<episode>7</episode>")
}

func TestCollectionAggregateProducesSharedShowAndSeasonMetadata(t *testing.T) {
	db, _ := workerFixture(t)
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO collection(id,m_id,s_id,type,name,path,enabled,aggregate_enabled,aggregate_season_number)
		VALUES(1,15,100,2,'Chapter one','library',1,1,2),(2,15,101,2,'Chapter two','library',1,1,3);
		INSERT INTO video(id,bvid,name,upper_name,collection_id,episode_number) VALUES
		(1,'BV1abcdefgh2','First','Author',1,1),(2,'BV1abcdefgh3','Second','Author',2,1);
		INSERT INTO page(id,video_id,pid,cid,name) VALUES(1,1,1,42,'First'),(2,2,1,43,'Second');`); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	library, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer library.Close()
	series := filepath.Join("library", "Author", "Author合集")
	for _, tc := range []struct {
		id                        int32
		folder, stem, seasonTitle string
	}{
		{1, "Season 02", "S02E01 - First", "Chapter one"},
		{2, "Season 03", "S03E01 - Second", "Chapter two"},
	} {
		season := filepath.Join(series, tc.folder)
		if err := library.MkdirAll(season, 0o750); err != nil {
			t.Fatal(err)
		}
		page, err := db.DownloadPage(ctx, tc.id)
		if err != nil {
			t.Fatal(err)
		}
		meta, err := db.PageMediaMetadata(ctx, page.ID)
		if err != nil {
			t.Fatal(err)
		}
		group, err := libraryGroupForPage(ctx, db, page, meta, root, filepath.Join(season, tc.stem+".mp4"))
		if err != nil || group.SeriesDir != series || group.SeasonDir != season || group.ID != "collection-up-15" ||
			group.Title != "Author合集" || group.SeasonTitle != tc.seasonTitle || group.Episode != 1 {
			t.Fatalf("aggregate group: %+v (%v)", group, err)
		}
		nfo := filepath.Join(season, tc.stem+".nfo")
		if err := createLibraryNFO(ctx, db, nil, page, library, nfo, "", meta, group, nil); err != nil {
			t.Fatal(err)
		}
		for path, want := range map[string]string{
			filepath.Join(series, "tvshow.nfo"): "<title>Author合集</title>",
			filepath.Join(season, "season.nfo"): "<title>" + tc.seasonTitle + "</title>",
			nfo:                                 "<episode>1</episode>",
		} {
			if raw, err := library.ReadFile(path); err != nil || !strings.Contains(string(raw), want) {
				t.Fatalf("%s missing %q: %s (%v)", path, want, raw, err)
			}
		}
	}
}
