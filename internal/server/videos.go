package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"biligo/internal/database"

	"github.com/gin-gonic/gin"
)

func (s *Server) videos(c *gin.Context) {
	var query database.VideoListQuery
	if err := c.ShouldBindQuery(&query); err != nil {
		c.JSON(http.StatusBadRequest, APIResponse{StatusCode: http.StatusBadRequest, Data: "invalid video query"})
		return
	}
	videos, err := s.listVideos(c.Request.Context(), query)
	switch {
	case errors.Is(err, database.ErrVideoPagination):
		c.JSON(http.StatusBadRequest, APIResponse{StatusCode: http.StatusBadRequest, Data: err.Error()})
	case errors.Is(err, database.ErrVideoSchema):
		c.JSON(http.StatusServiceUnavailable, APIResponse{StatusCode: http.StatusServiceUnavailable, Data: err.Error()})
	case err != nil:
		s.logger.Error("list videos", "error", err)
		c.JSON(http.StatusInternalServerError, APIResponse{StatusCode: http.StatusInternalServerError, Data: "could not list videos"})
	default:
		c.JSON(http.StatusOK, APIResponse{StatusCode: http.StatusOK, Data: videos})
	}
}

func (s *Server) videoDetail(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("param"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, APIResponse{StatusCode: http.StatusBadRequest, Data: "Bad request: 无效的视频ID"})
		return
	}
	video, err := s.db.GetVideo(c.Request.Context(), int32(id))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		c.JSON(http.StatusNotFound, APIResponse{StatusCode: http.StatusNotFound, Data: fmt.Sprintf("Primary key not found: %d", id)})
	case errors.Is(err, database.ErrVideoSchema):
		c.JSON(http.StatusServiceUnavailable, APIResponse{StatusCode: http.StatusServiceUnavailable, Data: err.Error()})
	case err != nil:
		s.logger.Error("read video", "error", err)
		c.JSON(http.StatusInternalServerError, APIResponse{StatusCode: http.StatusInternalServerError, Data: "could not read video"})
	default:
		titleCtx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
		defer cancel()
		video.Video.BangumiTitle = s.bili.BangumiTitle(titleCtx, video.Video.BangumiSeason, video.Video.BangumiEpisode)
		c.JSON(http.StatusOK, APIResponse{StatusCode: http.StatusOK, Data: video})
	}
}

func (s *Server) videosLive(c *gin.Context) {
	var query database.VideoListQuery
	if err := c.ShouldBindQuery(&query); err != nil {
		c.JSON(http.StatusBadRequest, APIResponse{StatusCode: http.StatusBadRequest, Data: "invalid video query"})
		return
	}
	streamSnapshots(c, s.logger, "videos", func(ctx context.Context) (database.VideoList, error) {
		return s.listVideos(ctx, query)
	})
}

func (s *Server) listVideos(ctx context.Context, query database.VideoListQuery) (database.VideoList, error) {
	videos, err := s.db.ListVideos(ctx, query)
	if err == nil && videos.FileSizeStatsPending {
		if queueErr := s.db.QueueVideoSizeBackfill(ctx); queueErr != nil && ctx.Err() == nil {
			s.logger.Error("queue video size backfill", "error", queueErr)
		}
	}
	if err == nil {
		s.fillBangumiTitles(ctx, videos.Videos)
	}
	return videos, err
}

func (s *Server) fillBangumiTitles(ctx context.Context, videos []database.VideoInfo) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for i := range videos {
		video := &videos[i]
		video.BangumiTitle = s.bili.BangumiTitle(ctx, video.BangumiSeason, video.BangumiEpisode)
	}
}
