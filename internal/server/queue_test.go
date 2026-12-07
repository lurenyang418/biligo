package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"biligo/internal/database"
)

func TestQueueStatusAndPendingCancellation(t *testing.T) {
	s, db := newTestServer(t, "secret-token")
	ctx := context.Background()
	id, err := db.EnqueueTask(ctx, database.TaskSpec{Type: "delete_video", DedupeKey: "42", Payload: []byte(`{"video_id":42,"credential":"hidden"}`)})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", token)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	rec := call(http.MethodGet, "/api/queue-status", "secret-token")
	var snapshot struct {
		Data queueSnapshot `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &snapshot); err != nil || rec.Code != http.StatusOK ||
		len(snapshot.Data.VideoDelete.Tasks) != 1 || snapshot.Data.VideoDelete.Tasks[0].ID != id ||
		len(snapshot.Data.Tasks) != 1 || snapshot.Data.Tasks[0].ID != id || snapshot.Data.Tasks[0].Status != database.TaskPending ||
		snapshot.Data.Counts.Pending != 1 ||
		strings.Contains(rec.Body.String(), "hidden") || snapshot.Data.Add.Tasks == nil {
		t.Fatalf("unexpected queue response: %d %s %v", rec.Code, rec.Body, err)
	}
	path := "/api/queue/tasks/" + id
	if rec := call(http.MethodDelete, path, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated cancel returned %d", rec.Code)
	}
	if rec := call(http.MethodDelete, path, "secret-token"); rec.Code != http.StatusOK {
		t.Fatalf("cancel returned %d: %s", rec.Code, rec.Body)
	}
	if rec := call(http.MethodDelete, path, "secret-token"); rec.Code != http.StatusBadRequest {
		t.Fatalf("duplicate cancel returned %d", rec.Code)
	}

	streamCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/queue/live?token=secret-token", nil).WithContext(streamCtx)
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/event-stream" ||
		!strings.Contains(rec.Body.String(), "event: ready\ndata: connected\n\n") ||
		!strings.Contains(rec.Body.String(), "event: queue\ndata: {") {
		t.Fatalf("unexpected stream: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
}
