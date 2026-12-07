package task

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"biligo/internal/bilibili"
	"biligo/internal/database"
)

func TestCredentialRefreshRetriesWorkerHandlerOnLoginError(t *testing.T) {
	db, _ := workerFixture(t)
	ctx := t.Context()
	credential := bilibili.Credential{Sessdata: "session", BiliJCT: "csrf", Buvid3: "device", DedeUserID: "42", ACTimeValue: "refresh"}
	if err := db.SaveCredential(ctx, &credential); err != nil {
		t.Fatal(err)
	}
	checks := 0
	client := bilibili.New(taskHTTPFixture(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "passport.bilibili.com" || !strings.HasSuffix(r.URL.Path, "/cookie/info") {
			t.Fatalf("unexpected request: %s", r.URL.Path)
		}
		checks++
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"code":0,"data":{"refresh":false}}`))}, nil
	}))
	attempts := 0
	handler := WithCredentialRefresh(db, client, func(context.Context, database.Task, func(int64, int64) error) error {
		attempts++
		if attempts == 1 {
			return fmt.Errorf("reading source: %w", bilibili.ErrCredential)
		}
		return nil
	})
	if err := handler(ctx, database.Task{}, nil); err != nil || attempts != 2 || checks != 1 {
		t.Fatalf("handler attempts = %d, cookie checks = %d, error = %v", attempts, checks, err)
	}
}
