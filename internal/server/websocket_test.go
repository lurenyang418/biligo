package server

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"biligo/internal/database"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestDashboardWebSocket(t *testing.T) {
	if os.Getenv("BILIGO_WEBSOCKET_TEST") != "1" {
		t.Skip("set BILIGO_WEBSOCKET_TEST=1 to allow a local listener")
	}
	token := "样本-token"
	app, db := newTestServer(t, token)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if err := db.InitializeCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	app.cfg.FavoriteScanInterval = 5 * time.Minute
	now := time.Now().Truncate(time.Second)
	if _, err := db.ScheduleSourceScans(ctx, now, app.cfg.FavoriteScanInterval, true); err != nil {
		t.Fatal(err)
	}
	local := httptest.NewServer(app.Handler())
	defer local.Close()
	address := "ws" + strings.TrimPrefix(local.URL, "http") + "/api/ws"
	protocol := base64.RawURLEncoding.EncodeToString([]byte(token))
	for _, tc := range []struct {
		name      string
		protocols []string
		origin    string
		status    int
	}{
		{name: "missing", status: http.StatusUnauthorized},
		{name: "invalid", protocols: []string{"invalid-token"}, status: http.StatusUnauthorized},
		{name: "wrong origin", protocols: []string{protocol}, origin: "https://different.example", status: http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headers := http.Header{}
			if tc.origin != "" {
				headers.Set("Origin", tc.origin)
			}
			conn, response, err := websocket.Dial(ctx, address, &websocket.DialOptions{Subprotocols: tc.protocols, HTTPHeader: headers})
			if conn != nil {
				_ = conn.CloseNow()
			}
			if err == nil || response == nil || response.StatusCode != tc.status {
				t.Fatalf("status=%v error=%v, want HTTP %d", response, err, tc.status)
			}
		})
	}
	connect := func() *websocket.Conn {
		t.Helper()
		conn, _, err := websocket.Dial(ctx, address, &websocket.DialOptions{
			Subprotocols: []string{protocol},
			HTTPHeader:   http.Header{"Origin": {local.URL}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if conn.Subprotocol() != protocol {
			_ = conn.CloseNow()
			t.Fatal("browser subprotocol was not accepted")
		}
		t.Cleanup(func() { _ = conn.CloseNow() })
		return conn
	}
	write := func(conn *websocket.Conn, command socketCommand) {
		t.Helper()
		if err := wsjson.Write(ctx, conn, command); err != nil {
			t.Fatal(err)
		}
	}
	conn := connect()
	write(conn, socketCommand{Subscribe: "tasks"})
	var tasks struct {
		Status database.SourceScanStatus `json:"tasks"`
	}
	if err := wsjson.Read(ctx, conn, &tasks); err != nil || tasks.Status.Running || tasks.Status.LastRun != nil ||
		tasks.Status.NextRun == nil || !tasks.Status.NextRun.Equal(now.Add(app.cfg.FavoriteScanInterval)) {
		t.Fatalf("initial tasks = %+v, %v", tasks, err)
	}
	id, err := db.EnqueueTask(ctx, database.TaskSpec{Type: database.SyncFavoriteTask, Payload: []byte("{}"), DedupeKey: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	job, err := db.ClaimTask(ctx, []string{database.SyncFavoriteTask}, time.Minute)
	if err != nil || job == nil || job.ID != id {
		t.Fatalf("claim scan = %+v, %v", job, err)
	}
	if err := wsjson.Read(ctx, conn, &tasks); err != nil || !tasks.Status.Running || tasks.Status.LastRun == nil {
		t.Fatalf("active tasks = %+v, %v", tasks, err)
	}
	write(conn, socketCommand{Unsubscribe: "tasks"})
	// The download snapshot acknowledges that the unsubscribe was processed
	// before a finishing scan changes the task topic.
	write(conn, socketCommand{Subscribe: "downloads"})
	var downloads struct {
		Items []database.ActiveDownload `json:"downloads"`
	}
	if err := wsjson.Read(ctx, conn, &downloads); err != nil || downloads.Items == nil || len(downloads.Items) != 0 {
		t.Fatalf("downloads = %+v, %v", downloads, err)
	}
	if err := db.FinishTask(ctx, *job, true, false, "", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO source(id,kind,external_key,name,path,enabled,meta_json) VALUES(1,'favorite','42','fixture','favorites',1,'{"f_id":42}');
		INSERT INTO video(id,bvid,name,source_id) VALUES(1,'BV1abcdefgh2','fixture video',1);
		INSERT INTO page(id,video_id,pid,cid,name) VALUES(1,1,1,44,'part one');`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.QueuePageDownload(ctx, 1); err != nil {
		t.Fatal(err)
	}
	download, err := db.ClaimTask(ctx, []string{database.DownloadFavoritePageTask}, time.Minute)
	if err != nil || download == nil {
		t.Fatalf("claim download = %+v, %v", download, err)
	}
	if err := db.UpdateTaskProgress(ctx, *download, 40, 100); err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Read(ctx, conn, &downloads); err != nil || len(downloads.Items) != 1 ||
		downloads.Items[0].Done != 40 || downloads.Items[0].Total != 100 {
		t.Fatalf("active download = %+v, %v", downloads, err)
	}
	if err := db.UpdateDownloadProgress(ctx, *download, database.DownloadTransferProgress{
		Phase: "下载音频流", FileName: "fixture.mp4", Done: 50, Total: 100, Speed: 21,
	}); err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Read(ctx, conn, &downloads); err != nil || len(downloads.Items) != 1 ||
		downloads.Items[0].Speed != 21 || downloads.Items[0].ETA == nil || *downloads.Items[0].ETA != 3 ||
		downloads.Items[0].Phase != "下载音频流" || downloads.Items[0].FileName != "fixture.mp4" {
		t.Fatalf("download rate = %+v, %v", downloads, err)
	}
	write(conn, socketCommand{Subscribe: "sysInfo"})
	var sys struct {
		Info systemInfo `json:"sysInfo"`
	}
	if err := wsjson.Read(ctx, conn, &sys); err != nil || sys.Info.TotalDisk == 0 || sys.Info.TotalMemory == 0 {
		t.Fatalf("system snapshot = %+v, %v", sys, err)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "")
	reconnected := connect()
	write(reconnected, socketCommand{Subscribe: "tasks"})
	tasks.Status = database.SourceScanStatus{}
	if err := wsjson.Read(ctx, reconnected, &tasks); err != nil || tasks.Status.Running || tasks.Status.LastFinish == nil {
		t.Fatalf("tasks after reconnect = %+v, %v", tasks, err)
	}
	if err := reconnected.Close(websocket.StatusNormalClosure, ""); err != nil {
		t.Fatalf("close reconnected socket: %v", err)
	}
}
