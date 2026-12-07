package server

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDatabaseRestoreRoutes(t *testing.T) {
	s, db := newTestServer(t, "restore-token")
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	backup, err := db.Maintain(ctx, "backup")
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(*backup.BackupPath)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", "backup.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(part, file); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	call := func(path, contentType, token string, input io.Reader) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, input)
		req.Header.Set("Authorization", token)
		req.Header.Set("Content-Type", contentType)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	const restore = "/api/database/restore"
	const upload = "/api/database/restore-upload"
	if rec := call(restore, "application/json", "", strings.NewReader(`{"backup_file":"ignored"}`)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous restore = %d", rec.Code)
	}
	if rec := call(restore, "application/json", "restore-token", strings.NewReader(`{"backup_file":"../outside.sqlite"}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid backup name = %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(upload, form.FormDataContentType(), "restore-token", &body); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"restart_required":true`) {
		t.Fatalf("upload restore = %d %s", rec.Code, rec.Body.String())
	}
	named := strings.NewReader(`{"backup_file":"` + filepath.Base(*backup.BackupPath) + `"}`)
	if rec := call(restore, "application/json", "restore-token", named); rec.Code != http.StatusConflict {
		t.Fatalf("second restore = %d %s", rec.Code, rec.Body.String())
	}
}
