package server

import (
	"fmt"
	"html"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

const maxPageSubtitles = 8 << 20

var subtitleLanguageTag = regexp.MustCompile(`(?i)^(?:ai-)?[a-z]{2,3}(?:-[a-z0-9]{2,8})*$`)
var srtTiming = regexp.MustCompile(`^(\d{2,}:[0-5]\d:[0-5]\d)[,.](\d{3})[ \t]+-->[ \t]+(\d{2,}:[0-5]\d:[0-5]\d)[,.](\d{3})(?:[ \t]+.*)?$`)
var srtTag = regexp.MustCompile(`</?(?:b|i|u|font)(?:[ \t]+[^<>]*)?>`)

type localSubtitleTrack struct {
	Tag      string `json:"tag"`
	Language string `json:"language"`
	WebVTT   string `json:"webvtt"`
}

func (s *Server) pageSubtitles(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("param"), 10, 32)
	if err != nil || id <= 0 {
		biliError(c, http.StatusBadRequest, "无效的分 P ID")
		return
	}
	path, err := s.db.PageMediaPath(c.Request.Context(), int32(id))
	if err != nil {
		s.mediaError(c, err)
		return
	}
	tracks := []localSubtitleTrack{}
	if path != nil {
		local, err := openLocalMedia(s.cfg.MediaDir)
		if err != nil {
			s.mediaError(c, err)
			return
		}
		defer local.root.Close()
		if name, ok := local.relative(*path); ok {
			tracks = local.subtitleTracks(name)
		}
	}
	biliOK(c, tracks)
}

func (m *localMedia) subtitleTracks(name string) []localSubtitleTrack {
	tracks := []localSubtitleTrack{}
	media := m.open(name, videoMIME)
	if media == nil {
		return tracks
	}
	_ = media.file.Close()
	if media.info.Size() == 0 {
		return tracks
	}
	dir := filepath.Dir(name)
	stem := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	entries, err := fs.ReadDir(m.root.FS(), filepath.ToSlash(dir))
	if err != nil {
		return tracks
	}
	remaining := int64(maxPageSubtitles)
	for _, entry := range entries {
		filename := entry.Name()
		ext := filepath.Ext(filename)
		if entry.Type()&fs.ModeSymlink != 0 || !strings.EqualFold(ext, ".srt") {
			continue
		}
		tag := "und"
		base := strings.TrimSuffix(filename, ext)
		if base != stem {
			suffix, matches := strings.CutPrefix(base, stem+".")
			if !matches || !subtitleLanguageTag.MatchString(suffix) {
				continue
			}
			tag = suffix
		}
		file := m.open(filepath.Join(dir, filename), map[string]string{".srt": "text/plain"})
		if file == nil {
			continue
		}
		if file.info.Size() <= 0 || file.info.Size() > remaining {
			_ = file.file.Close()
			continue
		}
		body, err := io.ReadAll(io.LimitReader(file.file, remaining+1))
		_ = file.file.Close()
		if err != nil || int64(len(body)) > remaining {
			continue
		}
		remaining -= int64(len(body))
		if vtt := srtToWebVTT(string(body)); vtt != "" {
			tracks = append(tracks, localSubtitleTrack{Tag: tag, Language: strings.TrimPrefix(strings.ToLower(tag), "ai-"), WebVTT: vtt})
		}
	}
	return tracks
}

func srtToWebVTT(raw string) string {
	raw = strings.TrimPrefix(raw, "\ufeff")
	raw = strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n")
	if strings.ContainsRune(raw, 0) {
		return ""
	}
	var vtt strings.Builder
	vtt.WriteString("WEBVTT\n\n")
	written := false
	lines := strings.Split(raw, "\n")
	for i := 0; i < len(lines); {
		line := strings.TrimSpace(lines[i])
		i++
		timing := srtTiming.FindStringSubmatch(line)
		if timing == nil {
			continue
		}
		start := i
		for i < len(lines) && strings.TrimSpace(lines[i]) != "" {
			i++
		}
		if start == i {
			continue
		}
		fmt.Fprintf(&vtt, "%s.%s --> %s.%s\n", timing[1], timing[2], timing[3], timing[4])
		for _, line := range lines[start:i] {
			vtt.WriteString(html.EscapeString(srtTag.ReplaceAllString(line, "")))
			vtt.WriteByte('\n')
		}
		vtt.WriteByte('\n')
		written = true
	}
	if !written {
		return ""
	}
	return vtt.String()
}
