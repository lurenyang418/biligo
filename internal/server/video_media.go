package server

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"biligo/internal/database"

	"github.com/gin-gonic/gin"
)

var videoMIME = map[string]string{
	".mp4": "video/mp4", ".m4v": "video/x-m4v", ".webm": "video/webm",
	".mkv": "video/x-matroska", ".mov": "video/quicktime", ".avi": "video/x-msvideo",
	".wmv": "video/x-ms-wmv", ".flv": "video/x-flv", ".m4a": "audio/mp4", ".mp3": "audio/mpeg",
}
var coverMIME = map[string]string{".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".webp": "image/webp"}

type mediaFile struct {
	file        *os.File
	info        fs.FileInfo
	contentType string
}
type localMedia struct {
	root *os.Root
	abs  string
}

func openLocalMedia(dir string) (*localMedia, error) {
	if dir == "" {
		return nil, fs.ErrNotExist
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, err
	}
	return &localMedia{root: root, abs: abs}, nil
}

func (m *localMedia) relative(path string) (string, bool) {
	if path == "" || strings.Contains(path, "://") {
		return "", false
	}
	if abs, err := filepath.Abs(path); err == nil {
		if rel, err := filepath.Rel(m.abs, abs); err == nil && filepath.IsLocal(rel) && (rel != "." || filepath.IsAbs(path)) {
			return rel, true
		}
	}
	if filepath.IsLocal(path) && filepath.Clean(path) != "." {
		return filepath.Clean(path), true
	}
	return "", false
}

func (m *localMedia) open(name string, types map[string]string) *mediaFile {
	contentType := types[strings.ToLower(filepath.Ext(name))]
	if contentType == "" {
		return nil
	}
	info, err := m.root.Stat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	file, err := m.root.Open(name)
	if err != nil {
		return nil
	}
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		return nil
	}
	return &mediaFile{file: file, info: info, contentType: contentType}
}

func (m *localMedia) video(media database.VideoMedia) *mediaFile {
	if media.Path != nil {
		if path, ok := m.relative(*media.Path); ok {
			if file := m.open(path, videoMIME); file != nil {
				return file
			}
			if entries, err := fs.ReadDir(m.root.FS(), filepath.ToSlash(path)); err == nil {
				for _, entry := range entries {
					if file := m.open(filepath.Join(path, entry.Name()), videoMIME); file != nil {
						return file
					}
				}
			}
		}
	}
	for _, page := range media.Pages {
		if page.Path != nil {
			if path, ok := m.relative(*page.Path); ok {
				if file := m.open(path, videoMIME); file != nil {
					return file
				}
			}
		}
	}
	return nil
}

func serveMedia(c *gin.Context, media *mediaFile, cache string) {
	defer media.file.Close()
	c.Header("Content-Type", media.contentType)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", cache)
	http.ServeContent(c.Writer, c.Request, media.info.Name(), media.info.ModTime(), media.file)
}

func (s *Server) videoStream(c *gin.Context) {
	if pid, exists := c.GetQuery("pid"); exists {
		if _, err := strconv.ParseInt(pid, 10, 32); err != nil {
			c.String(http.StatusBadRequest, "Invalid pid")
			return
		}
	}
	record, err := s.db.VideoMedia(c.Request.Context(), c.Param("param"), true)
	if err != nil {
		s.mediaError(c, err)
		return
	}
	local, err := openLocalMedia(s.cfg.MediaDir)
	if err != nil {
		s.mediaError(c, err)
		return
	}
	defer local.root.Close()
	file := local.video(record)
	if file == nil {
		s.mediaError(c, fs.ErrNotExist)
		return
	}
	if file.info.Size() == 0 {
		_ = file.file.Close()
		c.Header("Cache-Control", "no-store")
		c.String(http.StatusForbidden, "充电视频未充电")
		return
	}
	serveMedia(c, file, "private, no-cache")
}

func (s *Server) mediaError(c *gin.Context, err error) {
	c.Header("Cache-Control", "no-store")
	switch {
	case errors.Is(err, sql.ErrNoRows), errors.Is(err, fs.ErrNotExist):
		c.Status(http.StatusNotFound)
	case errors.Is(err, database.ErrVideoSchema):
		c.Status(http.StatusServiceUnavailable)
	default:
		s.logger.Error("read local media", "error", err)
		c.Status(http.StatusInternalServerError)
	}
}

func (s *Server) videoBVID(c *gin.Context) {
	link, err := s.db.VideoLink(c.Request.Context(), c.Param("param"))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		c.JSON(http.StatusNotFound, APIResponse{StatusCode: http.StatusNotFound, Data: "video not found"})
		return
	case errors.Is(err, database.ErrVideoSchema):
		c.JSON(http.StatusServiceUnavailable, APIResponse{StatusCode: http.StatusServiceUnavailable, Data: err.Error()})
		return
	case err != nil:
		s.logger.Error("read video link", "error", err)
		c.JSON(http.StatusInternalServerError, APIResponse{StatusCode: http.StatusInternalServerError, Data: "could not read video link"})
		return
	}
	webURL := "https://www.bilibili.com/video/" + url.PathEscape(link.BVID)
	if link.SourceType != nil && link.EpisodeID != nil {
		switch *link.SourceType {
		case 1:
			webURL = "https://www.bilibili.com/bangumi/play/ep" + url.PathEscape(*link.EpisodeID)
		case 2:
			webURL = "https://www.bilibili.com/cheese/play/ep" + url.PathEscape(*link.EpisodeID)
		}
	}
	c.JSON(http.StatusOK, APIResponse{StatusCode: http.StatusOK, Data: gin.H{"bvid": link.BVID, "title": link.Title, "bilibili_url": webURL}})
}

func (s *Server) videoCover(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("param"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, APIResponse{StatusCode: http.StatusBadRequest, Data: "Bad request: 无效的视频ID"})
		return
	}
	media, err := s.db.VideoMedia(c.Request.Context(), strconv.FormatInt(id, 10), false)
	if err != nil {
		s.mediaError(c, err)
		return
	}
	local, err := openLocalMedia(s.cfg.MediaDir)
	if err != nil {
		s.mediaError(c, err)
		return
	}
	defer local.root.Close()
	for _, path := range local.coverCandidates(media) {
		if file := local.open(path, coverMIME); file != nil {
			if file.info.Size() > 0 {
				c.Header("X-Image-Cache", "LOCAL")
				serveMedia(c, file, "public, max-age=86400, stale-while-revalidate=604800")
				return
			}
			_ = file.file.Close()
		}
	}
	s.mediaError(c, fs.ErrNotExist)
}

func (m *localMedia) coverCandidates(media database.VideoMedia) []string {
	var paths []string
	extensionOrder := []string{".jpg", ".jpeg", ".png", ".webp"}
	suffixes := []string{"thumb", "poster", "fanart"}
	addImage := func(base string) {
		for _, ext := range extensionOrder {
			paths = append(paths, base+ext)
		}
	}
	addSidecars := func(path string) {
		stem := strings.TrimSuffix(path, filepath.Ext(path))
		for _, suffix := range suffixes {
			addImage(stem + "-" + suffix)
		}
	}
	for _, page := range media.Pages {
		if page.Image != nil {
			if path, ok := m.relative(strings.TrimSpace(*page.Image)); ok {
				paths = append(paths, path)
			}
		}
		if page.Path != nil {
			if path, ok := m.relative(strings.TrimSpace(*page.Path)); ok {
				addSidecars(path)
			}
		}
	}
	if media.Path == nil {
		return paths
	}
	dir, ok := m.relative(strings.TrimSpace(*media.Path))
	if !ok {
		return paths
	}
	info, err := m.root.Stat(dir)
	if (err == nil && !info.IsDir()) || (err != nil && filepath.Ext(dir) != "") {
		addSidecars(dir)
		dir = filepath.Dir(dir)
	}
	for _, name := range []string{"folder", "poster", "thumb", "fanart"} {
		addImage(filepath.Join(dir, name))
	}
	if name := filepath.Base(dir); name != "." {
		for _, suffix := range suffixes {
			addImage(filepath.Join(dir, name+"-"+suffix))
		}
	}
	if media.SeasonNumber != nil && *media.SeasonNumber > 0 {
		for _, suffix := range suffixes {
			addImage(filepath.Join(dir, fmt.Sprintf("Season%02d-%s", *media.SeasonNumber, suffix)))
		}
	}
	return paths
}
