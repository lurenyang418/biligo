package task

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"biligo/internal/database"
)

func TestNFOSettingsUpdateExistingDatesAndPreserveTags(t *testing.T) {
	ctx := t.Context()
	db, logger := workerFixture(t)
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for name, body := range map[string]string{
		"saved.mp4": "fixture-media",
		"saved.nfo": `<?xml version="1.0" encoding="UTF-8"?><movie><title>Fixture &amp; title</title><genre>原有标签</genre><premiered>2025-12-01</premiered><year>2025</year><ratings><rating><year>1999</year></rating></ratings></movie>`,
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO config_items(key_name,value_json)
			VALUES ('nfo_config','{"enabled":true,"time_type":"pubtime","include_genre":true,"format_type":"detailed"}');
		INSERT INTO video(id,bvid,name,pubtime,favtime) VALUES(4,'BV1abcdefgh2','fixture','2025-12-01 00:00:00',1796342400);
		INSERT INTO page(id,video_id,pid,cid,name,path) VALUES(8,4,1,1,'fixture','saved.mp4');`); err != nil {
		t.Fatal(err)
	}

	if _, err := db.SaveSettings(ctx, map[string]json.RawMessage{"nfo_include_genre": json.RawMessage("false")}); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.SQL.QueryRowContext(ctx, "SELECT count(*) FROM task_queue WHERE task_type=?", database.RefreshNFODatesTask).Scan(&count); err != nil || count != 0 {
		t.Fatalf("changing genres unexpectedly queued a date rewrite: %d %v", count, err)
	}
	if _, err := db.SaveSettings(ctx, map[string]json.RawMessage{"nfo_time_type": json.RawMessage(`"favtime"`)}); err != nil {
		t.Fatal(err)
	}
	var jobID string
	if err := db.SQL.QueryRowContext(ctx, "SELECT public_id FROM task_queue WHERE task_type=?", database.RefreshNFODatesTask).Scan(&jobID); err != nil {
		t.Fatal(err)
	}
	runTestWorker(t, NewWorker(db, logger, map[string]Handler{
		database.RefreshNFODatesTask: RefreshNFODatesHandler(db, root),
	}, Options{Workers: 1, PollInterval: 5 * time.Millisecond}))
	statusEventually(t, db, jobID, database.TaskCompleted)
	body, err := os.ReadFile(filepath.Join(root, "saved.nfo"))
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"<premiered>2026-12-04</premiered>", "<year>2026</year>", "<genre>原有标签</genre>",
		"<title>Fixture &amp; title</title>", "<ratings><rating><year>1999</year></rating></ratings>"} {
		if !strings.Contains(string(body), fragment) {
			t.Fatalf("missing %q in %s", fragment, body)
		}
	}
	var settings string
	if err := db.SQL.QueryRowContext(ctx, "SELECT value_json FROM config_items WHERE key_name='nfo_config'").Scan(&settings); err != nil ||
		!strings.Contains(settings, `"format_type":"detailed"`) || !strings.Contains(settings, `"time_type":"favtime"`) {
		t.Fatalf("legacy NFO settings not merged: %q %v", settings, err)
	}
}

func TestNewNFODatesAndGenres(t *testing.T) {
	page := database.DownloadPage{BVID: "BV1abcdefgh2"}
	meta := database.PageMediaMetadata{VideoTitle: "原始视频", Pubtime: "2025-12-01 00:00:00", Favtime: "2026-12-04 10:00:00"}
	body, err := renderLibraryNFO(page, meta, "", "favtime", []string{"动画 & 电影"}, libraryGroup{})
	if err != nil || !strings.Contains(body, "<premiered>2026-12-04</premiered>") || !strings.Contains(body, "<genre>动画 &amp; 电影</genre>") {
		t.Fatalf("new NFO = %s, %v", body, err)
	}
	meta.Favtime = "0"
	body, err = renderLibraryNFO(page, meta, "", "favtime", nil, libraryGroup{})
	if err != nil || !strings.Contains(body, "<premiered>2025-12-01</premiered>") || strings.Contains(body, "<genre>") {
		t.Fatalf("fallback NFO = %s, %v", body, err)
	}
}
