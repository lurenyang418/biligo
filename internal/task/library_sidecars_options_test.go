package task

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"
)

func TestDownloadLibrarySidecarsRespectsCoverAndNFOFlags(t *testing.T) {
	ctx := t.Context()
	db, _ := workerFixture(t)
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO source(id,kind,external_key,name,path,enabled,download_cover,download_nfo,download_danmaku,download_subtitle,meta_json)
		VALUES(1,'favorite','42','fav','favorites',1,0,0,0,0,'{"f_id":42}');
		INSERT INTO video(id,bvid,name,source_id,cover) VALUES(1,'BV1abcdefgh2','Only Video',1,'https://i0.hdslb.com/cover.jpg');
		INSERT INTO page(id,video_id,pid,cid,name,image) VALUES(1,1,1,44,'part 1','https://i0.hdslb.com/thumb.jpg');
	`); err != nil {
		t.Fatal(err)
	}

	mediaRoot := t.TempDir()
	relPath := filepath.Join("favorites", "Only Video.mp4")
	absPath := filepath.Join(mediaRoot, relPath)
	if err := os.MkdirAll(filepath.Dir(absPath), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(absPath, []byte("video-bytes"), 0o640); err != nil {
		t.Fatal(err)
	}

	if _, err := db.QueuePageDownload(ctx, 1); err != nil {
		t.Fatal(err)
	}
	job, err := db.ClaimTask(ctx, []string{database.DownloadFavoritePageTask}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	page, err := db.DownloadPage(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if page.DownloadCover || page.DownloadNFO {
		t.Fatalf("expected cover and nfo disabled, got %+v", page)
	}
	if err := db.RecordPageDownload(ctx, *job, page, relPath, 11); err != nil {
		t.Fatal(err)
	}

	library, err := os.OpenRoot(mediaRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer library.Close()

	// Nil client ensures any accidental cover/tag network request would fail.
	if err := downloadLibrarySidecars(ctx, db, nil, *job, page, library, relPath, relPath, map[string]bilibili.CoverImage{}); err != nil {
		t.Fatalf("downloadLibrarySidecars: %v", err)
	}

	entries, err := os.ReadDir(filepath.Dir(absPath))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "Only Video.mp4" {
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		t.Fatalf("expected only video file, found %v", names)
	}

	var pageStatus, videoStatus uint32
	if err := db.SQL.QueryRowContext(ctx, `SELECT p.download_status, v.download_status FROM page p JOIN video v ON v.id=p.video_id WHERE p.id=1`).
		Scan(&pageStatus, &videoStatus); err != nil {
		t.Fatal(err)
	}
	wantPageMask := uint32(database.PageCoverMask | database.PageNFOMask | (7 << 3))
	if pageStatus&wantPageMask != wantPageMask {
		t.Fatalf("expected page media/cover/nfo status satisfied, got %#x", pageStatus)
	}
	if videoStatus&(1<<31) == 0 {
		t.Fatalf("expected video download_status completed, got %#x", videoStatus)
	}
}
