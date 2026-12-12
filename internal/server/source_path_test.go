package server

import (
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSourcePathRelocationKeepsOriginalsUntilCommit(t *testing.T) {
	s, db := newTestServer(t, "fixture-token")
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO source(id,kind,external_key,path,enabled,meta_json) VALUES(1,'favorite','42','old',1,'{"f_id":42}'),(2,'favorite','43','old',1,'{"f_id":43}');
		INSERT INTO video(id,bvid,name,source_id,path) VALUES(1,'one','first',1,'old/nested'),(2,'two','other source',2,'old/nested');
		INSERT INTO page(id,video_id,pid,cid,path) VALUES(1,1,1,42,'old/nested/first.mp4'),
			(2,1,2,43,'old/nested/shared.mp4'),(3,2,1,43,'old/nested/shared.mp4');
	`); err != nil {
		t.Fatal(err)
	}
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(s.cfg.MediaDir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("old/nested/first.mp4", "video")
	write("old/nested/first.en.srt", "subtitle")
	write("old/nested/shared.mp4", "shared")
	write("new/nested/shared.mp4", "unrelated destination")
	call := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/video-sources/favorite/1/reset-path", strings.NewReader(body))
		req.Header.Set("Authorization", "fixture-token")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	checkFile := func(name, expected string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(s.cfg.MediaDir, name))
		if err != nil || string(got) != expected {
			t.Fatalf("%s = %q (%v), want %q", name, got, err, expected)
		}
	}
	checkMissing := func(name string) {
		t.Helper()
		if _, err := os.Lstat(filepath.Join(s.cfg.MediaDir, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("expected %s absent, got %v", name, err)
		}
	}
	if rec := call(`{"new_path":"../outside"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("escaped destination: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(`{"new_path":"new"}`); rec.Code != http.StatusConflict {
		t.Fatalf("destination conflict: %d %s", rec.Code, rec.Body.String())
	}
	checkFile("old/nested/first.mp4", "video")
	checkFile("new/nested/shared.mp4", "unrelated destination")
	checkMissing("new/nested/first.mp4")
	checkMissing("new/nested/first.en.srt")
	var directory string
	if err := db.SQL.QueryRowContext(ctx, "SELECT path FROM source WHERE id=1").Scan(&directory); err != nil || directory != "old" {
		t.Fatalf("failed relocation changed source path: %q (%v)", directory, err)
	}

	if err := os.Remove(filepath.Join(s.cfg.MediaDir, "new/nested/shared.mp4")); err != nil {
		t.Fatal(err)
	}
	rec := call(`{"new_path":"new"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"moved_files_count":2`) ||
		!strings.Contains(rec.Body.String(), `"retained_files_count":1`) {
		t.Fatalf("relocation: %d %s", rec.Code, rec.Body.String())
	}
	checkFile("new/nested/first.mp4", "video")
	checkFile("new/nested/first.en.srt", "subtitle")
	checkFile("new/nested/shared.mp4", "shared")
	checkFile("old/nested/shared.mp4", "shared")
	checkMissing("old/nested/first.mp4")

	rec = call(`{"new_path":"future","apply_rename_rules":false}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"moved_files_count":0`) {
		t.Fatalf("source-only path update = %d %s", rec.Code, rec.Body.String())
	}
	detail, err := db.GetVideo(ctx, 1)
	if err != nil || detail.Video.Path != "new/nested" || detail.Pages[0].Path == nil || *detail.Pages[0].Path != "new/nested/first.mp4" ||
		detail.Source == nil || detail.Source.ID != 1 {
		t.Fatalf("unexpected paths after relocation: %+v (%v)", detail, err)
	}
}
