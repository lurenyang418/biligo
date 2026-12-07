package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"biligo/internal/database"

	"github.com/gin-gonic/gin"
)

type queueItem struct {
	ID          string `json:"task_id"`
	Type        string `json:"task_type"`
	Description string `json:"description"`
	CreatedAt   string `json:"created_at"`
}

type queueTaskEntry struct {
	ID              string `json:"task_id"`
	Type            string `json:"task_type"`
	Status          string `json:"status"`
	Description     string `json:"description"`
	Attempts        int    `json:"attempts"`
	MaxAttempts     int    `json:"max_attempts"`
	ProgressDone    int64  `json:"progress_done"`
	ProgressTotal   int64  `json:"progress_total"`
	CancelRequested bool   `json:"cancel_requested"`
	LastError       string `json:"last_error,omitempty"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
}

type queueGroup struct {
	Length     int         `json:"length"`
	Processing bool        `json:"is_processing"`
	Tasks      []queueItem `json:"tasks"`
}
type configQueue struct {
	UpdateLength int         `json:"update_length"`
	ReloadLength int         `json:"reload_length"`
	Processing   bool        `json:"is_processing"`
	UpdateTasks  []queueItem `json:"update_tasks"`
	ReloadTasks  []queueItem `json:"reload_tasks"`
}
type queueSnapshot struct {
	Scanning    bool                     `json:"is_scanning"`
	Counts      database.QueueTaskCounts `json:"counts"`
	Tasks       []queueTaskEntry         `json:"tasks"`
	Delete      queueGroup               `json:"delete_queue"`
	VideoDelete queueGroup               `json:"video_delete_queue"`
	Add         queueGroup               `json:"add_queue"`
	Danmaku     queueGroup               `json:"danmaku_queue"`
	AIRename    queueGroup               `json:"ai_rename_queue"`
	Config      configQueue              `json:"config_queue"`
	Media       queueGroup               `json:"media_queue"`
}

func (s *Server) loadQueue(ctx context.Context) (queueSnapshot, error) {
	records, counts, err := s.db.RecentQueueTasks(ctx, 50)
	group := func() queueGroup { return queueGroup{Tasks: []queueItem{}} }
	result := queueSnapshot{
		Counts:      counts,
		Tasks:       make([]queueTaskEntry, 0, len(records)),
		Delete:      group(),
		VideoDelete: group(),
		Add:         group(),
		Danmaku:     group(),
		AIRename:    group(),
		Media:       group(),
		Config:      configQueue{UpdateTasks: []queueItem{}, ReloadTasks: []queueItem{}},
	}
	if err != nil {
		return result, err
	}
	groups := map[string]*queueGroup{
		"delete_video_source": &result.Delete, database.DeleteSourceTask: &result.Delete,
		"delete_video": &result.VideoDelete, database.DeleteVideoTask: &result.VideoDelete,
		"add_video_source": &result.Add, database.RefreshDanmakuTask: &result.Danmaku,
		"ai_rename_history":      &result.AIRename,
		"merge_downloaded_media": &result.Media, database.DownloadFavoritePageTask: &result.Media,
		database.RefreshNFODatesTask: &result.Media,
	}
	for _, rec := range records {
		desc := taskDescription(rec.Type, rec.Payload)
		result.Tasks = append(result.Tasks, queueTaskEntry{
			ID:              rec.ID,
			Type:            rec.Type,
			Status:          rec.Status,
			Description:     desc,
			Attempts:        rec.Attempts,
			MaxAttempts:     rec.MaxAttempts,
			ProgressDone:    rec.ProgressDone,
			ProgressTotal:   rec.ProgressTotal,
			CancelRequested: rec.CancelRequested,
			LastError:       rec.LastError,
			CreatedAt:       rec.CreatedAt,
			UpdatedAt:       rec.UpdatedAt,
		})

		if rec.Status != database.TaskPending && rec.Status != database.TaskProcessing {
			continue
		}
		item := queueItem{rec.ID, rec.Type, desc, rec.CreatedAt}
		processing := rec.Status == database.TaskProcessing
		if isSyncTaskType(rec.Type) {
			result.Scanning = result.Scanning || processing
		}
		if g := groups[rec.Type]; g != nil {
			g.Processing = g.Processing || processing
			if !processing {
				g.Tasks = append(g.Tasks, item)
				g.Length++
			}
			continue
		}
		switch rec.Type {
		case "update_config":
			result.Config.Processing = result.Config.Processing || processing
			if !processing {
				result.Config.UpdateTasks = append(result.Config.UpdateTasks, item)
				result.Config.UpdateLength++
			}
		case "reload_config":
			result.Config.Processing = result.Config.Processing || processing
			if !processing {
				result.Config.ReloadTasks = append(result.Config.ReloadTasks, item)
				result.Config.ReloadLength++
			}
		}
	}
	return result, nil
}

func isSyncTaskType(taskType string) bool {
	switch taskType {
	case database.SyncFavoriteTask, database.SyncWatchLaterTask, database.SyncCollectionTask,
		database.SyncSubmissionTask, database.SyncBangumiTask, database.SyncPugvTask:
		return true
	}
	return false
}

func taskDescription(taskType string, payload json.RawMessage) string {
	var data struct {
		SourceType string `json:"source_type"`
		SourceID   int32  `json:"source_id"`
		VideoID    *int32 `json:"video_id"`
		PageID     *int32 `json:"page_id"`
		Name       string `json:"name"`
	}
	_ = json.Unmarshal(payload, &data)
	switch taskType {
	case database.SyncFavoriteTask:
		if data.SourceID > 0 {
			return fmt.Sprintf("扫描收藏夹 #%d", data.SourceID)
		}
		return "扫描收藏夹"
	case database.SyncWatchLaterTask:
		return "扫描稍后再看"
	case database.SyncCollectionTask:
		if data.SourceID > 0 {
			return fmt.Sprintf("扫描合集 #%d", data.SourceID)
		}
		return "扫描合集"
	case database.SyncSubmissionTask:
		if data.SourceID > 0 {
			return fmt.Sprintf("扫描 UP 主投稿 #%d", data.SourceID)
		}
		return "扫描 UP 主投稿"
	case database.SyncBangumiTask:
		if data.SourceID > 0 {
			return fmt.Sprintf("扫描番剧 #%d", data.SourceID)
		}
		return "扫描番剧"
	case database.SyncPugvTask:
		if data.SourceID > 0 {
			return fmt.Sprintf("扫描课程 #%d", data.SourceID)
		}
		return "扫描课程"
	case database.DownloadFavoritePageTask:
		if data.PageID != nil {
			return fmt.Sprintf("下载分 P #%d", *data.PageID)
		}
		return "下载视频分 P"
	case database.BackfillVideoSizesTask:
		return "统计视频文件大小"
	case database.SendScanNotificationTask:
		return "发送扫描通知"
	case database.RefreshNFODatesTask:
		return "更新 NFO 日期"
	case "delete_video_source", database.DeleteSourceTask:
		return fmt.Sprintf("删除视频源 %s:%d", data.SourceType, data.SourceID)
	case "delete_video", database.DeleteVideoTask:
		if data.VideoID != nil {
			return fmt.Sprintf("删除视频 #%d", *data.VideoID)
		}
		return "删除视频"
	case "add_video_source":
		return "添加视频源 " + data.Name
	case database.RefreshDanmakuTask:
		if data.VideoID != nil {
			return fmt.Sprintf("刷新视频弹幕 #%d", *data.VideoID)
		}
		if data.PageID != nil {
			return fmt.Sprintf("刷新分 P 弹幕 #%d", *data.PageID)
		}
		return "刷新弹幕"
	case "ai_rename_history":
		return fmt.Sprintf("AI 批量重命名 %s:%d", data.SourceType, data.SourceID)
	case "update_config":
		return "更新配置任务"
	case "reload_config":
		return "重载配置任务"
	case "merge_downloaded_media":
		return "合并已下载音视频"
	default:
		return taskType
	}
}

func (s *Server) queueStatus(c *gin.Context) {
	snapshot, err := s.loadQueue(c.Request.Context())
	if err != nil {
		s.logger.Error("read task queue", "error", err)
		c.JSON(http.StatusInternalServerError, APIResponse{StatusCode: http.StatusInternalServerError, Data: "could not read task queue"})
		return
	}
	c.JSON(http.StatusOK, APIResponse{StatusCode: http.StatusOK, Data: snapshot})
}

func (s *Server) cancelQueueTask(c *gin.Context) {
	id := strings.TrimSpace(c.Param("param"))
	if id == "" {
		c.JSON(http.StatusBadRequest, APIResponse{StatusCode: http.StatusBadRequest, Data: "Bad request: 任务ID不能为空"})
		return
	}
	cancelled, err := s.db.CancelTask(c.Request.Context(), id, true)
	switch {
	case errors.Is(err, database.ErrQueueReadOnly):
		c.JSON(http.StatusServiceUnavailable, APIResponse{StatusCode: http.StatusServiceUnavailable, Data: err.Error()})
	case err != nil:
		s.logger.Error("cancel queued task", "error", err)
		c.JSON(http.StatusInternalServerError, APIResponse{StatusCode: http.StatusInternalServerError, Data: "could not cancel task"})
	case !cancelled:
		c.JSON(http.StatusBadRequest, APIResponse{StatusCode: http.StatusBadRequest, Data: "Bad request: 任务不存在、已完成或已申请取消"})
	default:
		c.JSON(http.StatusOK, APIResponse{StatusCode: http.StatusOK, Data: gin.H{"success": true, "task_id": id, "message": "已提交取消请求"}})
	}
}

func (s *Server) queueLive(c *gin.Context) {
	streamSnapshots(c, s.logger, "queue", s.loadQueue)
}
