package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConfigMigrationPreviewsAndFillsMissingSettings(t *testing.T) {
	s, db := newTestServer(t, "fixture-token")
	ctx := t.Context()
	const legacy = `{"auth_token":"old-fixture","credential":{"sessdata":"fixture-cookie","bili_jct":"csrf","buvid3":"device","dedeuserid":"42"},"interval":132,"scan_deleted_videos":false,"video_name":3,"notification":{"webhook_url":"https://example.test","webhook_bearer_token":"private-fixture"},"submission_scan_strategy":{"batch_size":12,"adaptive_enabled":true,"adaptive_max_hours":36},"danmaku_update_policy":{"enabled":true,"fresh_days":5},"danmaku_option":{"font":"Fixture Font","width_ratio":1.4}}`
	if _, err := db.SQL.ExecContext(ctx, "CREATE TABLE config (data TEXT NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, "INSERT INTO config(data) VALUES (?)", legacy); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO config_items(key_name,value_json)
		VALUES ('scan_deleted_videos','true'), ('biligo_favorites_next_scan_at','1000')`); err != nil {
		t.Fatal(err)
	}

	handler := s.Handler()
	check := func(method, path, token, body string, status int, fragments ...string) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		result := rec.Body.String()
		if rec.Code != status || strings.Contains(result, "fixture-cookie") ||
			strings.Contains(result, "private-fixture") || strings.Contains(result, "old-fixture") {
			t.Fatalf("%s %s = %d %s", method, path, rec.Code, result)
		}
		for _, fragment := range fragments {
			if !strings.Contains(result, fragment) {
				t.Fatalf("missing %q from %s", fragment, result)
			}
		}
	}
	const status = "/api/config/migration/status"
	const migrate = "/api/config/migrate"
	check(http.MethodGet, status, "", "", http.StatusUnauthorized)
	check(http.MethodPost, migrate, "", `{}`, http.StatusUnauthorized)
	check(http.MethodGet, status, "fixture-token", "", http.StatusOK, `"current_version":0`, `"legacy_detected":true`, `"pending":true`)
	check(http.MethodPost, migrate, "fixture-token", `{} {}`, http.StatusBadRequest)
	if _, err := db.SQL.ExecContext(ctx, "UPDATE config SET data=?", `["private-fixture"]`); err != nil {
		t.Fatal(err)
	}
	check(http.MethodPost, migrate, "fixture-token", `{}`, http.StatusBadRequest)
	if _, err := db.SQL.ExecContext(ctx, "UPDATE config SET data=?", legacy); err != nil {
		t.Fatal(err)
	}
	check(http.MethodPost, migrate, "fixture-token", `{"dry_run":true}`, http.StatusOK,
		`"applied":false`, `"mapped_keys":["credential","danmaku_option","danmaku_update_policy","interval","notification","submission_scan_strategy"]`, `"unmapped_keys":["video_name"]`)
	check(http.MethodGet, status, "fixture-token", "", http.StatusOK, `"pending":true`, `"last_migrated_at":null`)
	var count int
	if err := db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM config_items
		WHERE key_name IN ('interval','credential','config_schema_version')`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("configuration rows after preview = %d, %v", count, err)
	}
	if _, err := db.SQL.ExecContext(ctx, `CREATE TRIGGER reject_migration BEFORE INSERT ON config_items
		WHEN NEW.key_name='config_schema_version' BEGIN SELECT RAISE(ABORT,'fixture'); END`); err != nil {
		t.Fatal(err)
	}
	check(http.MethodPost, migrate, "fixture-token", `{}`, http.StatusInternalServerError)
	if err := db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM config_items
		WHERE key_name IN ('interval','credential','config_schema_version')`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("configuration rows after rollback = %d, %v", count, err)
	}
	if _, err := db.SQL.ExecContext(ctx, "DROP TRIGGER reject_migration"); err != nil {
		t.Fatal(err)
	}
	check(http.MethodPost, migrate, "fixture-token", `{"dry_run":false}`, http.StatusOK, `"applied":true`)
	check(http.MethodGet, status, "fixture-token", "", http.StatusOK, `"current_version":4`, `"pending":false`, `"last_migrated_at":"`)
	check(http.MethodPost, migrate, "fixture-token", `{}`, http.StatusOK, `"applied":false`, `"mapped_keys":[]`)
	check(http.MethodGet, "/api/config/item/scan_deleted_videos", "fixture-token", "", http.StatusOK, `"value":true`)
	check(http.MethodGet, "/api/config/item/interval", "fixture-token", "", http.StatusOK, `"value":132`)
	var value string
	if err := db.SQL.QueryRowContext(ctx, `SELECT new_value FROM config_changes WHERE key_name='credential'`).Scan(&value); err != nil || value != `"[redacted]"` {
		t.Fatal("migration must store a redacted audit record")
	}
	if err := db.SQL.QueryRowContext(ctx, "SELECT data FROM config").Scan(&value); err != nil || value != legacy {
		t.Fatal("legacy data was modified")
	}
	if err := db.SQL.QueryRowContext(ctx, "SELECT COUNT(*) FROM config_items WHERE key_name='biligo_favorites_next_scan_at'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("cached schedule count = %d, %v", count, err)
	}
	if _, err := db.SQL.ExecContext(ctx, `UPDATE config_items SET value_json='3' WHERE key_name='config_schema_version';
		DELETE FROM config_items WHERE key_name='danmaku_option'`); err != nil {
		t.Fatal(err)
	}
	check(http.MethodPost, migrate, "fixture-token", `{}`, http.StatusOK, `"applied":true`, `"mapped_keys":["danmaku_option"]`)
	check(http.MethodGet, "/api/config", "fixture-token", "", http.StatusOK,
		`"submission_scan_batch_size":12`, `"submission_adaptive_scan":true`, `"submission_adaptive_max_hours":36`,
		`"danmaku_update_enabled":true`, `"danmaku_update_fresh_days":5`, `"danmaku_font":"Fixture Font"`, `"danmaku_width_ratio":1.4`)
}
