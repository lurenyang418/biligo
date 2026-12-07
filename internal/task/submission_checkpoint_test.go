package task

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"
)

func TestSubmissionScanResumesWithinPageAfterReopening(t *testing.T) {
	for _, mode := range []struct {
		name             string
		dynamic, changed bool
	}{
		{"WBI", false, false}, {"changed WBI page", false, true}, {"dynamic", true, false},
	} {
		t.Run(mode.name, func(t *testing.T) {
			ctx := t.Context()
			path := filepath.Join(t.TempDir(), "biligo.sqlite")
			open := func() *database.DB {
				t.Helper()
				db, err := database.Open(ctx, path)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = db.Close() })
				return db
			}
			db := open()
			if _, err := db.InitializeEmptyDatabase(ctx); err != nil {
				t.Fatal(err)
			}
			if err := db.InitializeTaskQueue(ctx); err != nil {
				t.Fatal(err)
			}
			if err := db.InitializeCatalog(ctx); err != nil {
				t.Fatal(err)
			}
			sourceID, err := db.CreateSubmission(ctx, "Uploader", "uploader",
				database.SubmissionOptions{UID: 42, UseDynamic: mode.dynamic}, database.FavoriteOptions{})
			if err != nil {
				t.Fatal(err)
			}
			var pages []string
			var details []string
			interrupted := true
			client := bilibili.New(taskHTTPFixture(func(req *http.Request) (*http.Response, error) {
				q := req.URL.Query()
				var body string
				status := http.StatusOK
				switch req.URL.Path {
				case "/x/web-interface/nav":
					body = `{"code":0,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/4932caff0ff746eab6f01bf08b70ac45.png"}}}`
				case "/x/space/wbi/arc/search":
					page := q.Get("pn")
					pages = append(pages, page)
					var items string
					if page == "1" {
						items = `{"bvid":"BV1abcdefgh2","created":100}`
						if mode.changed && !interrupted {
							items = `{"bvid":"BV1abcdefgh5","created":400},` + items
						}
					} else {
						items = `{"bvid":"BV1abcdefgh3","created":200},{"bvid":"BV1abcdefgh4","created":300}`
						if mode.changed && !interrupted {
							items = `{"bvid":"BV1abcdefgh4","created":300},{"bvid":"BV1abcdefgh3","created":200}`
						}
					}
					body = fmt.Sprintf(`{"code":0,"data":{"page":{"count":31},"list":{"vlist":[%s]}}}`, items)
				case "/x/polymer/web-dynamic/v1/feed/space":
					offset := q.Get("offset")
					pages = append(pages, offset)
					var items []string
					entry := func(bvid string, pub int) string {
						return fmt.Sprintf(`{"type":"DYNAMIC_TYPE_AV","modules":{"module_author":{"pub_ts":%d},
							"module_dynamic":{"major":{"archive":{"bvid":%q}}}}}`, pub, bvid)
					}
					if offset == "" {
						items = append(items, entry("BV1abcdefgh2", 100))
					} else {
						items = append(items, entry("BV1abcdefgh3", 200), entry("BV1abcdefgh4", 300))
					}
					body = fmt.Sprintf(`{"code":0,"data":{"has_more":%t,"offset":"second","items":[%s]}}`, offset == "", strings.Join(items, ","))
				case "/x/web-interface/view":
					bvid := q.Get("bvid")
					details = append(details, bvid)
					if bvid == "BV1abcdefgh4" && interrupted {
						status = http.StatusBadRequest
					} else {
						body = fmt.Sprintf(`{"code":0,"data":{"aid":42,"bvid":%q,"pages":[{"cid":42,"page":1}]}}`, bvid)
					}
				default:
					t.Fatalf("unexpected endpoint: %s", req.URL)
				}
				return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
			}))
			claim := func() database.Task {
				t.Helper()
				record, err := db.ClaimTask(ctx, []string{database.SyncSubmissionTask}, time.Minute)
				if err != nil || record == nil {
					t.Fatalf("claim: %v (%v)", record, err)
				}
				return *record
			}
			run := func(job database.Task) error {
				return SourceSyncHandler(db, client, database.SubmissionKind, true)(ctx, job, func(done, total int64) error {
					return db.UpdateTaskProgress(ctx, job, done, total)
				})
			}
			first := claim()
			if err := run(first); err == nil {
				t.Fatal("expected interrupted scan")
			}
			checkpoint, err := db.ReadSubmissionCheckpoint(ctx, first)
			if err != nil || checkpoint == nil || checkpoint.Page != 2 || checkpoint.Index != 1 || checkpoint.Done != 2 {
				t.Fatalf("checkpoint = %+v (%v)", checkpoint, err)
			}
			if err := db.FinishTask(ctx, first, false, true, "", 0); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			db = open()
			interrupted = false
			pages, details = nil, nil
			retry := claim()
			if retry.ID != first.ID || retry.Lease == first.Lease {
				t.Fatalf("unexpected task after restart: %+v", retry)
			}
			if err := run(retry); err != nil {
				t.Fatal(err)
			}
			wantPages, wantDetails := []string{"2"}, []string{"BV1abcdefgh4"}
			wantVideos := 3
			if mode.dynamic {
				wantPages = []string{"second"}
			}
			if mode.changed {
				wantPages = []string{"2", "1", "2"}
				wantDetails = []string{"BV1abcdefgh5", "BV1abcdefgh4"}
				wantVideos = 4
			}
			if !slices.Equal(pages, wantPages) || !slices.Equal(details, wantDetails) {
				t.Fatalf("after restart: pages %q, details %q; want %q, %q", pages, details, wantPages, wantDetails)
			}
			if checkpoint, err := db.ReadSubmissionCheckpoint(ctx, retry); err != nil || checkpoint != nil {
				t.Fatalf("finished checkpoint = %+v (%v)", checkpoint, err)
			}
			videos, err := db.SyncedSourceVideos(ctx, database.SubmissionKind, sourceID)
			if err != nil || len(videos) != wantVideos {
				t.Fatalf("synced videos = %v (%v)", videos, err)
			}
			var downloads int
			if err := db.SQL.QueryRowContext(ctx, "SELECT count(*) FROM task_queue WHERE task_type=?", database.DownloadFavoritePageTask).Scan(&downloads); err != nil || downloads != wantVideos {
				t.Fatalf("downloads = %d (%v), want %d", downloads, err, wantVideos)
			}
		})
	}
}
