package server

import (
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/gin-gonic/gin"
)

var logArchiveName = regexp.MustCompile(`^logs-(all|debug|info|warn|error)-[A-Za-z0-9_-]+\.csv$`)

type logArchive struct {
	Level    string `json:"level"`
	Name     string `json:"file_name"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
}

func (s *Server) logArchiveRoot() (*os.Root, error) {
	if s.cfg.DataDir == "" {
		return nil, fs.ErrNotExist
	}
	data, err := os.OpenRoot(s.cfg.DataDir)
	if err != nil {
		return nil, err
	}
	defer data.Close()
	return data.OpenRoot("logs")
}

func listLogArchives(root *os.Root) ([]logArchive, error) {
	files := make([]logArchive, 0)
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		matches := logArchiveName.FindStringSubmatch(entry.Name())
		if matches == nil || !entry.Type().IsRegular() {
			continue
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if info.Mode().IsRegular() {
			files = append(files, logArchive{matches[1], entry.Name(), info.Size(), info.ModTime().Unix()})
		}
	}
	slices.SortFunc(files, func(a, b logArchive) int {
		if a.Modified != b.Modified {
			if a.Modified > b.Modified {
				return -1
			}
			return 1
		}
		return strings.Compare(b.Name, a.Name)
	})
	return files, nil
}

func (s *Server) logFiles(c *gin.Context) {
	root, err := s.logArchiveRoot()
	if errors.Is(err, fs.ErrNotExist) {
		biliOK(c, gin.H{"files": []logArchive{}})
		return
	}
	if err != nil {
		biliError(c, http.StatusServiceUnavailable, "无法读取日志目录")
		return
	}
	defer root.Close()
	files, err := listLogArchives(root)
	if err != nil {
		biliError(c, http.StatusServiceUnavailable, "无法读取日志文件列表")
		return
	}
	biliOK(c, gin.H{"files": files})
}

func (s *Server) downloadLogFile(c *gin.Context) {
	name := c.Query("file")
	if name != "" && !logArchiveName.MatchString(name) {
		biliError(c, http.StatusBadRequest, "无效的日志文件名")
		return
	}
	root, err := s.logArchiveRoot()
	if errors.Is(err, fs.ErrNotExist) {
		biliError(c, http.StatusNotFound, "日志文件不存在")
		return
	}
	if err != nil {
		biliError(c, http.StatusServiceUnavailable, "无法读取日志目录")
		return
	}
	defer root.Close()

	if name == "" {
		level := c.Query("level")
		switch level {
		case "debug", "info", "warn", "error":
		default:
			level = "all"
		}
		files, err := listLogArchives(root)
		if err != nil {
			biliError(c, http.StatusServiceUnavailable, "无法读取日志文件列表")
			return
		}
		for _, file := range files {
			if file.Level == level {
				name = file.Name
				break
			}
		}
	}
	// Root confines resolution. Reject links and check the opened file
	// against the directory entry in case a log rotated between calls.
	expected, err := root.Lstat(name)
	if err != nil || !expected.Mode().IsRegular() {
		biliError(c, http.StatusNotFound, "日志文件不存在")
		return
	}
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		biliError(c, http.StatusNotFound, "日志文件不存在")
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(expected, info) {
		biliError(c, http.StatusNotFound, "日志文件不存在")
		return
	}
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	c.Header("Cache-Control", "no-store")
	http.ServeContent(c.Writer, c.Request, name, info.ModTime(), file)
}
