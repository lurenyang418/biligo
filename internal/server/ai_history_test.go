package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAIHistoryCleanupScopesExplicitRequests(t *testing.T) {
	s, db := newTestServer(t, "fixture-token")
	handler := s.Handler()
	call := func(path, token string, status int, content string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, nil)
		req.Header.Set("Authorization", token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != status || !strings.Contains(rec.Body.String(), content) {
			t.Fatalf("%s returned %d %s", path, rec.Code, rec.Body.String())
		}
	}
	const global = "/api/ai-rename/clear-cache"
	const scoped = "/api/ai-rename/clear-cache/watch_later/12"
	const token = "fixture-token"
	call(global, token, http.StatusOK, `"success":true`)
	if _, err := db.SQL.ExecContext(t.Context(), `
		CREATE TABLE ai_conversation_history(id INTEGER PRIMARY KEY,source_key TEXT,role TEXT,content TEXT);
		INSERT INTO ai_conversation_history(source_key,role,content) VALUES
		('watch_later_12','assistant','test'), ('watch_later_12','deepseek_session','fixture-secret'),
		('watch_later_123','assistant','test'), ('favorite_12','assistant','test');
	`); err != nil {
		t.Fatal(err)
	}
	count := func(want int, scopedOnly bool) {
		t.Helper()
		var got int
		statement := "SELECT count(*) FROM ai_conversation_history"
		if scopedOnly {
			statement += " WHERE source_key='watch_later_12'"
		}
		if err := db.SQL.QueryRowContext(t.Context(), statement).Scan(&got); err != nil || got != want {
			t.Fatalf("AI records: %d, want %d, %v", got, want, err)
		}
	}
	call(global, "", http.StatusUnauthorized, "")
	call(scoped, "", http.StatusUnauthorized, "")
	count(4, false)
	call(global+"/watch_later/0", token, http.StatusBadRequest, "")
	count(4, false)
	call(scoped, token, http.StatusOK, "2 条")
	count(0, true)
	count(2, false)
	call(scoped, token, http.StatusOK, "0 条")
	call(global, token, http.StatusOK, "2 条")
	count(0, false)
}
