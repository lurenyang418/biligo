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
		INSERT INTO source(id,kind,external_key,name,path,enabled,meta_json) VALUES(7,'bangumi','123','番剧 & 特别篇','shows',1,'{"season_id":"123"}');
		INSERT INTO video(id,bvid,name,source_id,season_number,ep_id,episode_number) VALUES
			(1,'BV1abcdefgh2','第一话',7,2,'11',NULL),(2,'BV1abcdefgh3','第二话',7,2,'12',7);
		INSERT INTO page(id,video_id,pid,cid,name) VALUES(1,1,1,101,'第一话'),(2,2,1,102,'第二话');`); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	library, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer library.Close()
	series := filepath.Join("shows", "番剧 & 特别篇")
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
