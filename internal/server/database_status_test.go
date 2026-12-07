package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"biligo/internal/database"
)

func TestDatabaseStatusUsesOpenDatabase(t *testing.T) {
	s, db := newTestServer(t, "status-token")
	req := httptest.NewRequest(http.MethodGet, "/api/database/status", nil)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d", rec.Code)
	}

	req.Header.Set("Authorization", "status-token")
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	var response struct {
		Data database.Status `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("database status = %d %s (%v)", rec.Code, rec.Body.String(), err)
	}
	var actualPath string
	if err := db.SQL.QueryRowContext(t.Context(), "SELECT file FROM pragma_database_list WHERE name='main'").Scan(&actualPath); err != nil {
		t.Fatal(err)
	}
	data := response.Data
	if data.Path != actualPath || data.DBSizeBytes <= 0 || len(data.Tables) != 13 {
		t.Fatalf("unexpected database status: %+v", data)
	}
	if data.Tables[0].Rows == 0 || data.Tables[len(data.Tables)-1].Rows != 0 {
		t.Fatalf("expected nonempty tables first and missing tables counted as zero: %+v", data.Tables)
	}
}

func TestDatabaseMaintenanceCreatesAndListsVerifiedBackup(t *testing.T) {
	s, db := newTestServer(t, "backup-token")
	ctx := t.Context()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, "INSERT INTO video(bvid,name) VALUES ('fixture','fixture')"); err != nil {
		t.Fatal(err)
	}
	handler := s.Handler()
	call := func(method, path, body, token string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	if rec := call(http.MethodPost, "/api/database/maintenance", `{"action":"backup"}`, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous backup = %d", rec.Code)
	}
	rec := call(http.MethodPost, "/api/database/maintenance", `{"action":"backup"}`, "backup-token")
	var backup struct {
		Data database.MaintenanceResult `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &backup); err != nil || rec.Code != http.StatusOK || !backup.Data.Success || backup.Data.BackupPath == nil {
		t.Fatalf("backup = %d %s (%v)", rec.Code, rec.Body.String(), err)
	}
	report, err := database.InspectDatabase(ctx, *backup.Data.BackupPath)
	if err != nil || !report.IntegrityOK || report.Counts["video"] != 1 {
		t.Fatalf("backup did not retain committed video: %+v (%v)", report, err)
	}

	rec = call(http.MethodGet, "/api/database/backups", "", "backup-token")
	var list struct {
		Data struct {
			Backups []database.BackupInfo `json:"backups"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("list = %d %s (%v)", rec.Code, rec.Body.String(), err)
	}
	items := list.Data.Backups
	if len(items) != 1 || items[0].Path != *backup.Data.BackupPath || items[0].SizeBytes <= 0 || items[0].IsImport {
		t.Fatalf("unexpected backups: %+v", items)
	}
}
