package server

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"sync/atomic"
	"time"

	"biligo/internal/applog"
	"biligo/internal/bilibili"
	"biligo/internal/config"
	"biligo/internal/database"
	"biligo/internal/network"
	"biligo/internal/notification"
	"biligo/internal/updates"
	"biligo/web"

	"github.com/gin-gonic/gin"
)

type Server struct {
	cfg              config.Config
	db               *database.DB
	logger           *slog.Logger
	logs             *applog.Buffer
	images           *imageProxyCache
	router           *gin.Engine
	assets           fs.FS
	bili             *bilibili.Client
	qr               qrSessions
	lastConfigReload atomic.Int64
	updates          *updates.Checker
	notifications    notification.Sender
	network          *network.ProxyTransport
	proxyProbe       func(context.Context, string) proxyTestResult
	systemInfo       systemInfoSampler
}

func New(cfg config.Config, db *database.DB, logger *slog.Logger) *Server {
	logs := applog.NewBuffer(10000)
	return NewWithLogs(cfg, db, slog.New(logs.Capture(logger.Handler())), logs)
}

func NewWithLogs(cfg config.Config, db *database.DB, logger *slog.Logger, logs *applog.Buffer) *Server {
	transport := network.NewProxyTransport(db.NetworkProxy)
	client := bilibili.New(network.NewBiliRateTransport(transport, db.BiliRequestRate))
	return NewWithNetwork(cfg, db, logger, logs, transport, client)
}

func NewWithNetwork(cfg config.Config, db *database.DB, logger *slog.Logger, logs *applog.Buffer,
	transport *network.ProxyTransport, client *bilibili.Client,
) *Server {
	gin.SetMode(gin.ReleaseMode)
	assets, err := fs.Sub(web.Files, "dist")
	if err != nil {
		panic("embedded frontend dist is missing: " + err.Error())
	}
	s := &Server{cfg: cfg, db: db, logger: logger, logs: logs, images: newImageProxyCache(), assets: assets,
		bili: client, network: transport, proxyProbe: probeProxy, updates: updates.FromEnvironment()}
	r := gin.New()
	_ = r.SetTrustedProxies(nil)
	r.Use(gin.Recovery(), s.cors(), s.requestLogger(), s.authenticate())
	r.PUT("/api/credential", s.updateBiliCredential)
	r.POST("/api/credential/test-refresh", s.testCredentialRefresh)
	r.POST("/api/ai-rename/clear-cache", s.clearAIHistory)
	r.POST("/api/ai-rename/clear-cache/:param/:param", s.clearAIHistory)
	r.GET("/api/auth/current-user", s.biliCurrentUser)
	r.POST("/api/auth/clear-credential", s.clearBiliCredential)
	r.POST("/api/auth/qr/generate", s.generateBiliQR)
	r.GET("/api/auth/qr/poll", s.pollBiliQR)
	r.GET("/api/user/favorites", s.biliFavoriteFolders)
	r.GET("/api/user/followings", s.biliFollowings)
	r.GET("/api/user/:param/favorites", s.biliFavoriteFolders)
	r.GET("/api/user/collections/:param", s.biliUserCollections)
	r.GET("/api/user/subscribed-collections", s.biliSubscribedCollections)
	r.GET("/api/submission/:param/videos", s.biliSubmissionVideos)
	r.PUT("/api/video-sources/submission/:param/selected-videos", s.updateSubmissionSelection)
	r.GET("/api/favorite/:param/validate", s.validateBiliFavorite)
	r.GET("/api/health", s.health)
	r.GET("/api/updates/beta", s.imageUpdateStatus)
	r.POST("/api/proxy/test", s.testProxy)
	r.GET("/api/proxy/image", s.proxyImage)
	r.HEAD("/api/proxy/image", s.proxyImage)
	r.GET("/api/logs", s.logsHistory)
	r.GET("/api/logs/stream", s.logsStream)
	r.GET("/api/logs/files", s.logFiles)
	r.GET("/api/logs/download", s.downloadLogFile)
	r.GET("/api/config/item/:param", s.getSetting)
	r.PUT("/api/config/item/:param", s.setSetting)
	r.POST("/api/config/batch", s.setSettings)
	r.GET("/api/config/history", s.settingHistory)
	r.GET("/api/config/notification", s.getNotificationConfig)
	r.POST("/api/config/notification", s.updateNotificationConfig)
	r.GET("/api/notification/status", s.notificationStatus)
	r.POST("/api/notification/test", s.testNotification)
	r.GET("/api/config/migration/status", s.configMigrationStatus)
	r.POST("/api/config/migrate", s.migrateConfig)
	r.POST("/api/config/validate", s.validateConfig)
	r.POST("/api/config/reload", s.reloadConfig(false))
	r.POST("/api/reload-config", s.reloadConfig(true))
	r.GET("/api/config/hot-reload/status", s.configReloadStatus)
	r.GET("/api/config", s.getConfig)
	r.POST("/api/config/name-preview", s.previewFilenameTemplates)
	r.PUT("/api/config", s.updateConfig)
	r.GET("/api/dashboard", s.dashboard)
	r.GET("/api/ingest/latest", s.ingests(false))
	r.GET("/api/ingest/recent", s.ingests(true))
	r.GET("/api/database/status", s.databaseStatus)
	r.GET("/api/database/backups", s.databaseBackups)
	r.POST("/api/database/maintenance", s.databaseMaintenance)
	r.POST("/api/database/restore", s.restoreDatabase)
	r.POST("/api/database/restore-upload", s.uploadDatabaseRestore)
	r.GET("/api/search", s.searchBilibili)
	r.GET("/api/bangumi/seasons/:param", s.bangumiSeasons)
	r.GET("/api/pugv/up-courses", s.pugvCourses)
	r.GET("/api/video-sources/bangumi/list", s.bangumiSourceChoices)
	r.GET("/api/queue-status", s.queueStatus)
	r.GET("/api/queue/live", s.queueLive)
	r.DELETE("/api/queue/tasks/:param", s.cancelQueueTask)
	r.GET("/api/setup/check", s.setupCheck)
	r.POST("/api/setup/auth-token", s.setupAuthToken)
	r.GET("/api/video-sources", s.videoSources)
	r.POST("/api/video-sources", s.createVideoSource)
	r.DELETE("/api/video-sources/:param/:param", s.deleteSource)
	r.POST("/api/task-control/refresh", s.refreshCatalog)
	r.GET("/api/task-control/status", s.taskControlStatus)
	r.POST("/api/task-control/pause", s.pauseTasks)
	r.POST("/api/task-control/resume", s.resumeTasks)
	r.PUT("/api/video-sources/:param/:param/enabled", s.setSourceEnabled)
	r.POST("/api/video-sources/:param/:param/retry-charge-videos", s.retryChargeVideos)
	r.POST("/api/video-sources/:param/:param/reset-path", s.resetSourcePath)
	r.PUT("/api/video-sources/:param/:param/scan-deleted", s.updateSourceDeletedMode(false))
	r.PUT("/api/video-sources/:param/:param/scan-deleted-once", s.updateSourceDeletedMode(true))
	r.PUT("/api/video-sources/:param/:param/download-options", s.updateSourceOptions)
	r.PUT("/api/video-sources/:param/:param/keyword-filters", s.updateFavoritePolicy)
	r.POST("/api/validate-regex", s.validateFavoriteRegex)
	r.GET("/api/video-sources/:param/:param/keyword-filters", s.getFavoritePolicy)
	r.POST("/api/pages/:param/download", s.queuePageDownload)
	r.GET("/api/pages/:param/subtitles", s.pageSubtitles)
	r.POST("/api/pages/:param/refresh-danmaku", s.refreshDanmaku(false))
	r.POST("/api/videos/:param/refresh-danmaku", s.refreshDanmaku(true))
	r.GET("/api/downloads/progress", s.downloadsProgress)
	r.GET("/api/ws", s.webSocket)
	r.GET("/api/downloads/tasks/:param", s.pageDownloadState)
	r.GET("/api/videos", s.videos)
	r.GET("/api/videos/live", s.videosLive)
	r.GET("/api/video-sources/live", s.videoSourcesLive)
	r.GET("/api/videos/:param", s.videoDetail)
	r.DELETE("/api/videos/:param", s.deleteVideo)
	r.POST("/api/videos/:param/reset", s.resetVideo)
	r.POST("/api/videos/:param/update-status", s.updateVideoStatus)
	r.POST("/api/videos/reset-all", s.resetVideos)
	r.POST("/api/videos/reset-specific-tasks", s.resetSpecificTasks)
	r.GET("/api/videos/:param/play-info", s.videoPlayInfo)
	r.GET("/api/videos/:param/subtitles/:language", s.videoSubtitle)
	r.GET("/api/videos/:param/bvid", s.videoBVID)
	r.GET("/api/videos/:param/cover", s.videoCover)
	r.HEAD("/api/videos/:param/cover", s.videoCover)
	r.GET("/api/videos/proxy-stream", s.proxyVideoStream)
	r.HEAD("/api/videos/proxy-stream", s.proxyVideoStream)
	r.GET("/api/videos/stream/:param", s.videoStream)
	r.HEAD("/api/videos/stream/:param", s.videoStream)
	r.GET("/api-docs/", s.apiDocumentation)
	r.GET("/api-docs/openapi.json", s.apiDocument)
	r.NoRoute(s.serveFallback)
	s.router = r
	return s
}

func (s *Server) Handler() http.Handler { return s.router }

func (s *Server) requestLogger() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		if strings.HasPrefix(c.Request.URL.Path, "/api/logs") {
			return
		}
		status := c.Writer.Status()
		attrs := []any{
			"method", c.Request.Method,
			"path", c.Request.URL.Path,
			"status", status,
			"bytes", c.Writer.Size(),
			"latency_ms", time.Since(start).Milliseconds(),
			"client", c.ClientIP(),
		}
		// Do not log query strings or authorization headers; EventSource uses a
		// query token for compatibility with the source application.
		switch {
		case status >= http.StatusInternalServerError:
			s.logger.Error("http request", attrs...)
		case status >= http.StatusBadRequest:
			s.logger.Warn("http request", attrs...)
		default:
			s.logger.Debug("http request", attrs...)
		}
	}
}

func (s *Server) cors() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", "*")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Authorization, Content-Type")
		c.Header("Access-Control-Expose-Headers", "Content-Disposition")
		if c.Request.Method == http.MethodOptions && c.GetHeader("Access-Control-Request-Method") != "" {
			c.Header("Access-Control-Max-Age", "86400")
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

func (s *Server) authenticate() gin.HandlerFunc {
	return func(c *gin.Context) {
		if isEventSourcePath(c.Request.URL.Path) {
			token := c.GetHeader("Authorization")
			if token == "" {
				token = c.Query("token")
			}
			stored, err := s.expectedToken(c)
			if err != nil || !tokensEqual(token, stored) {
				c.AbortWithStatusJSON(http.StatusUnauthorized, APIResponse{StatusCode: http.StatusUnauthorized, Data: nil})
				return
			}
			c.Next()
			return
		}
		if !strings.HasPrefix(c.Request.URL.Path, "/api/") || isPublicPath(c.Request.URL.Path) {
			c.Next()
			return
		}
		token := c.GetHeader("Authorization")
		if token == "" && isEventSourcePath(c.Request.URL.Path) {
			token = c.Query("token")
		}
		if token == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, APIResponse{StatusCode: http.StatusUnauthorized, Data: nil})
			return
		}
		stored, err := s.expectedToken(c)
		if err != nil {
			// Blank databases and pre-config schemas have no config_items table yet.
			// They remain inaccessible to protected APIs until migration/setup exists.
			c.AbortWithStatusJSON(http.StatusUnauthorized, APIResponse{StatusCode: http.StatusUnauthorized, Data: nil})
			return
		}
		if !tokensEqual(token, stored) {
			c.AbortWithStatusJSON(http.StatusUnauthorized, APIResponse{StatusCode: http.StatusUnauthorized, Data: nil})
			return
		}
		c.Next()
	}
}

func tokensEqual(provided, expected string) bool {
	if provided == "" || expected == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1
}

func (s *Server) expectedToken(c *gin.Context) (string, error) {
	if s.cfg.AuthToken != "" {
		return s.cfg.AuthToken, nil
	}
	return s.db.AuthToken(c.Request.Context())
}

func isEventSourcePath(p string) bool {
	return strings.HasPrefix(p, "/api/logs/stream") || strings.HasPrefix(p, "/api/videos/live") ||
		strings.HasPrefix(p, "/api/video-sources/live") || strings.HasPrefix(p, "/api/queue/live")
}

func isPublicPath(p string) bool {
	for _, prefix := range []string{
		"/api/health", "/api/proxy/image", "/api/setup/check", "/api/setup/auth-token",
		"/api/videos/stream", "/api/videos/proxy-stream",
	} {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	if p == "/api/ws" {
		return true
	}
	if strings.HasPrefix(p, "/api/videos/") && strings.HasSuffix(p, "/cover") {
		id := strings.TrimSuffix(strings.TrimPrefix(p, "/api/videos/"), "/cover")
		return id != "" && allASCIIDigits(id)
	}
	return false
}

func allASCIIDigits(value string) bool {
	for _, ch := range value {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return value != ""
}

func (s *Server) health(c *gin.Context) {
	if err := s.db.SQL.PingContext(c.Request.Context()); err != nil {
		c.JSON(http.StatusServiceUnavailable, APIResponse{StatusCode: http.StatusServiceUnavailable, Data: "database unavailable"})
		return
	}
	c.JSON(http.StatusOK, APIResponse{StatusCode: http.StatusOK, Data: gin.H{"status": "ok"}})
}

func (s *Server) setupCheck(c *gin.Context) {
	hasTable, err := s.db.HasTable(c.Request.Context(), "config_items")
	if err != nil {
		c.JSON(http.StatusInternalServerError, APIResponse{StatusCode: http.StatusInternalServerError, Data: "database check failed"})
		return
	}
	configured := false
	if hasTable {
		token, tokenErr := s.db.AuthToken(c.Request.Context())
		credential, credentialErr := s.db.HasCredential(c.Request.Context())
		if tokenErr != nil || credentialErr != nil {
			c.JSON(http.StatusInternalServerError, APIResponse{StatusCode: http.StatusInternalServerError, Data: "configuration check failed"})
			return
		}
		configured = token != "" || s.cfg.AuthToken != ""
		c.JSON(http.StatusOK, APIResponse{StatusCode: http.StatusOK, Data: gin.H{
			"needs_setup": !configured, "has_auth_token": configured, "has_credential": credential,
		}})
		return
	}
	c.JSON(http.StatusServiceUnavailable, APIResponse{StatusCode: http.StatusServiceUnavailable, Data: "database schema is not migrated for biligo"})
}

func (s *Server) setupAuthToken(c *gin.Context) {
	var request struct {
		AuthToken string `json:"auth_token"`
	}
	if err := c.ShouldBindJSON(&request); err != nil || strings.TrimSpace(request.AuthToken) == "" {
		c.JSON(http.StatusBadRequest, APIResponse{StatusCode: http.StatusBadRequest, Data: "auth_token is required"})
		return
	}
	if s.cfg.AuthToken != "" {
		c.JSON(http.StatusBadRequest, APIResponse{StatusCode: http.StatusBadRequest, Data: "auth token is managed by BILIGO_AUTH_TOKEN"})
		return
	}
	configured, err := s.db.SetInitialAuthToken(c.Request.Context(), request.AuthToken)
	if err != nil {
		c.JSON(http.StatusInternalServerError, APIResponse{StatusCode: http.StatusInternalServerError, Data: "could not store auth token"})
		return
	}
	if !configured {
		c.JSON(http.StatusBadRequest, APIResponse{StatusCode: http.StatusBadRequest, Data: "auth token is already configured"})
		return
	}
	c.JSON(http.StatusOK, APIResponse{StatusCode: http.StatusOK, Data: gin.H{"success": true, "message": "auth token configured"}})
}

func (s *Server) serveFallback(c *gin.Context) {
	requestPath := c.Request.URL.Path
	if strings.HasPrefix(requestPath, "/api/") || requestPath == "/api" {
		c.JSON(http.StatusNotFound, APIResponse{StatusCode: http.StatusNotFound, Data: "API route not found"})
		return
	}
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
		c.Header("Allow", "GET, HEAD")
		c.Status(http.StatusMethodNotAllowed)
		return
	}
	clean := strings.TrimPrefix(path.Clean("/"+requestPath), "/")
	if clean == "" {
		clean = "index.html"
	}
	for _, segment := range strings.Split(clean, "/") {
		if strings.HasPrefix(segment, ".") {
			c.Status(http.StatusNotFound)
			return
		}
	}
	if clean == "index.html" {
		if body, err := fs.ReadFile(s.assets, "index.html"); err == nil {
			http.ServeContent(c.Writer, c.Request, "index.html", time.Time{}, bytes.NewReader(body))
			return
		} else if !errors.Is(err, fs.ErrNotExist) {
			c.Status(http.StatusInternalServerError)
			return
		}
	} else if info, err := fs.Stat(s.assets, clean); err == nil && !info.IsDir() {
		http.ServeFileFS(c.Writer, c.Request, s.assets, clean)
		return
	}
	if !strings.Contains(path.Base(clean), ".") {
		for _, name := range []string{clean + ".html", "index.html", "200.html"} {
			if body, err := fs.ReadFile(s.assets, name); err == nil {
				http.ServeContent(c.Writer, c.Request, name, time.Time{}, bytes.NewReader(body))
				return
			} else if !errors.Is(err, fs.ErrNotExist) {
				c.Status(http.StatusInternalServerError)
				return
			}
		}
	}
	if clean == "index.html" || !strings.Contains(path.Base(clean), ".") {
		if body, err := web.Files.ReadFile("placeholder.html"); err == nil {
			http.ServeContent(c.Writer, c.Request, "index.html", time.Time{}, bytes.NewReader(body))
			return
		}
	}
	c.Status(http.StatusNotFound)
}

type APIResponse struct {
	StatusCode int `json:"status_code"`
	Data       any `json:"data"`
}
