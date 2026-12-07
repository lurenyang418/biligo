package server

import (
	"cmp"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"

	"github.com/gin-gonic/gin"
)

type videoPlayInfo struct {
	Success                 bool                 `json:"success"`
	Message                 *string              `json:"message,omitempty"`
	VideoStreams            []videoPlayStream    `json:"video_streams"`
	AudioStreams            []audioPlayStream    `json:"audio_streams"`
	SubtitleStreams         []subtitlePlayStream `json:"subtitle_streams"`
	VideoTitle              string               `json:"video_title"`
	VideoDuration           *int64               `json:"video_duration"`
	VideoQualityDescription string               `json:"video_quality_description"`
	VideoBVID               *string              `json:"video_bvid,omitempty"`
	BilibiliURL             *string              `json:"bilibili_url,omitempty"`
}
type videoPlayStream struct {
	URL                string   `json:"url"`
	BackupURLs         []string `json:"backup_urls"`
	Quality            uint32   `json:"quality"`
	QualityDescription string   `json:"quality_description"`
	Codecs             string   `json:"codecs"`
	Container          *string  `json:"container,omitempty"`
	Width              *uint32  `json:"width"`
	Height             *uint32  `json:"height"`
}
type audioPlayStream struct {
	URL                string   `json:"url"`
	BackupURLs         []string `json:"backup_urls"`
	Quality            uint32   `json:"quality"`
	QualityDescription string   `json:"quality_description"`
}
type subtitlePlayStream struct {
	Language    string `json:"language"`
	LanguageDoc string `json:"language_doc"`
	URL         string `json:"url"`
}

type playbackCacheEntry struct {
	Policy string `json:"policy,omitempty"`
	videoPlayInfo
}

func (s *Server) videoPlayInfo(c *gin.Context) {
	page, err := s.db.VideoPlayPage(c.Request.Context(), c.Param("param"))
	if errors.Is(err, sql.ErrNoRows) {
		biliError(c, http.StatusNotFound, "视频记录不存在")
		return
	}
	if err != nil {
		biliError(c, http.StatusServiceUnavailable, "无法读取视频信息")
		return
	}
	ctx := c.Request.Context()
	filter, err := s.db.GlobalStreamFilter(ctx)
	if err != nil {
		biliError(c, http.StatusServiceUnavailable, "无法读取在线播放画质设置")
		return
	}
	cred, ok := s.biliCredential(c)
	if !ok {
		return
	}
	cacheKey, err := json.Marshal(struct {
		Filter     *bilibili.StreamFilter
		Credential bilibili.Credential
		Page       database.VideoPlayPage
	}{filter, cred, page})
	if err != nil {
		biliError(c, http.StatusInternalServerError, "无法处理在线播放画质设置")
		return
	}
	// A policy is reusable only for the same page metadata, filter and account.
	policy := fmt.Sprintf("%x", sha256.Sum256(cacheKey))
	if c.Query("refresh") != "true" {
		var cached playbackCacheEntry
		if ok, cacheErr := s.db.PlayStreamCache(ctx, page.PageID, 45*time.Minute, &cached); cacheErr == nil &&
			ok && cached.Success && cached.Policy == policy {
			biliOK(c, cached.videoPlayInfo)
			return
		}
	}
	streams, err := s.playURLs(c, cred, page)
	if err != nil {
		biliOK(c, failedPlayInfo(page, err.Error()))
		return
	}
	if filter != nil {
		hadAudio := len(streams.Audio) > 0
		streams.Video = filterPlaybackStreams(filter, streams.Video, true)
		streams.Audio = filterPlaybackStreams(filter, streams.Audio, false)
		streams.Progressive = nil // Mixed streams do not report separate audio and video qualities.
		if len(streams.Video) == 0 || (hadAudio && len(streams.Audio) == 0) {
			biliOK(c, failedPlayInfo(page, bilibili.ErrNoStreams.Error()))
			return
		}
	}
	subtitleTracks, _ := s.bili.SubtitleURLs(c.Request.Context(), cred, page.BVID, page.CID)
	subtitles := make([]subtitlePlayStream, 0, len(subtitleTracks))
	for _, track := range subtitleTracks {
		language := bilibili.NormalizeSubtitleLanguage(track.Language)
		subtitles = append(subtitles, subtitlePlayStream{Language: track.Language, LanguageDoc: language, URL: fmt.Sprintf("/api/videos/%d/subtitles/%s", page.PageID, language)})
	}
	video := make([]videoPlayStream, 0, len(streams.Video)+len(streams.Progressive))
	audio := make([]audioPlayStream, 0, len(streams.Audio))
	for _, item := range streams.Video {
		urls := item.URLs()
		if len(urls) == 0 {
			continue
		}
		video = append(video, videoPlayStream{URL: urls[0], BackupURLs: urls[1:], Quality: uint32(item.Quality), QualityDescription: videoQuality(item.Quality), Codecs: videoCodec(item.CodecID, item.Codec), Container: strptr("dash"), Width: nil, Height: uintptr32(item.Height)})
	}
	for _, item := range streams.Progressive {
		urls := item.URLs()
		if len(urls) > 0 {
			video = append(video, videoPlayStream{URL: urls[0], BackupURLs: urls[1:], Quality: 0, QualityDescription: "混合流", Codecs: "未知", Container: strptr("flv")})
		}
	}
	for _, item := range streams.Audio {
		urls := item.URLs()
		if len(urls) > 0 {
			audio = append(audio, audioPlayStream{URL: urls[0], BackupURLs: urls[1:], Quality: uint32(item.Quality), QualityDescription: audioQuality(item.Quality)})
		}
	}
	duration := page.Duration
	url := pageURL(page)
	quality := "未知"
	if len(video) > 0 {
		quality = video[0].QualityDescription
	}
	response := videoPlayInfo{Success: true, VideoStreams: video, AudioStreams: audio, SubtitleStreams: subtitles, VideoTitle: page.Title, VideoDuration: &duration, VideoQualityDescription: quality, VideoBVID: &page.BVID, BilibiliURL: &url}
	// Playback links are short-lived and contain signed CDN query strings; keep
	// the cache TTL deliberately below their typical expiry.
	_ = s.db.SavePlayStreamCache(ctx, page.PageID, playbackCacheEntry{Policy: policy, videoPlayInfo: response})
	biliOK(c, response)
}

func failedPlayInfo(page database.VideoPlayPage, message string) videoPlayInfo {
	url := pageURL(page)
	return videoPlayInfo{Message: &message, VideoStreams: []videoPlayStream{}, AudioStreams: []audioPlayStream{},
		SubtitleStreams: []subtitlePlayStream{}, VideoTitle: page.Title, VideoQualityDescription: "获取失败",
		VideoDuration: &page.Duration, VideoBVID: &page.BVID, BilibiliURL: &url}
}

func filterPlaybackStreams(filter *bilibili.StreamFilter, streams []bilibili.Rendition, video bool) []bilibili.Rendition {
	type ranked struct {
		stream         bilibili.Rendition
		quality, codec int
	}
	list := make([]ranked, 0, len(streams))
	for _, stream := range streams {
		if quality, codec, ok := filter.Rank(stream, video); ok {
			list = append(list, ranked{stream, quality, codec})
		}
	}
	slices.SortStableFunc(list, func(a, b ranked) int {
		if a.quality != b.quality {
			return cmp.Compare(b.quality, a.quality)
		}
		if a.codec != b.codec {
			return cmp.Compare(b.codec, a.codec)
		}
		return cmp.Compare(b.stream.Bandwidth, a.stream.Bandwidth)
	})
	result := make([]bilibili.Rendition, 0, len(list))
	for _, item := range list {
		result = append(result, item.stream)
	}
	return result
}

func (s *Server) videoSubtitle(c *gin.Context) {
	page, err := s.db.VideoPlayPage(c.Request.Context(), c.Param("param"))
	if err != nil {
		biliError(c, http.StatusNotFound, "视频记录不存在")
		return
	}
	language := strings.ToLower(strings.TrimSpace(c.Param("language")))
	if !subtitleLanguageTag.MatchString(language) {
		biliError(c, http.StatusBadRequest, "无效的字幕语言")
		return
	}
	cred, ok := s.biliCredential(c)
	if !ok {
		return
	}
	tracks, err := s.bili.Subtitles(c.Request.Context(), cred, page.BVID, page.CID, true, language)
	if err != nil || len(tracks) == 0 {
		biliError(c, http.StatusNotFound, "字幕不存在")
		return
	}
	trackIndex := -1
	for i := range tracks {
		if bilibili.NormalizeSubtitleLanguage(tracks[i].Language) == language {
			trackIndex = i
			break
		}
	}
	if trackIndex < 0 {
		biliError(c, http.StatusNotFound, "字幕不存在")
		return
	}
	var output strings.Builder
	output.WriteString("WEBVTT\n\n")
	for _, cue := range tracks[trackIndex].Cues {
		fmt.Fprintf(&output, "%s --> %s\n%s\n\n", vttTimestamp(cue.From), vttTimestamp(cue.To), html.EscapeString(cue.Content))
	}
	c.Data(http.StatusOK, "text/vtt; charset=utf-8", []byte(output.String()))
}

func vttTimestamp(seconds float64) string {
	if seconds < 0 {
		seconds = 0
	}
	ms := int64(seconds*1000 + 0.5)
	hours := ms / 3_600_000
	minutes := (ms / 60_000) % 60
	secs := (ms / 1_000) % 60
	millis := ms % 1_000
	return fmt.Sprintf("%02d:%02d:%02d.%03d", hours, minutes, secs, millis)
}
func (s *Server) playURLs(c *gin.Context, cred bilibili.Credential, p database.VideoPlayPage) (bilibili.PlayURLs, error) {
	if p.CID <= 0 {
		return bilibili.PlayURLs{}, bilibili.ErrInvalidID
	}
	if p.SourceType != nil && p.EpisodeID != nil {
		switch *p.SourceType {
		case 1:
			return s.bili.BangumiPlayURLs(c.Request.Context(), cred, *p.EpisodeID, p.CID)
		case 2:
			return s.bili.PugvPlayURLs(c.Request.Context(), cred, p.BVID, *p.EpisodeID, p.CID)
		}
	}
	return s.bili.PlayURLs(c.Request.Context(), cred, p.BVID, p.CID)
}
func pageURL(p database.VideoPlayPage) string {
	if p.SourceType != nil && p.EpisodeID != nil {
		if *p.SourceType == 1 {
			return "https://www.bilibili.com/bangumi/play/ep" + *p.EpisodeID
		}
		if *p.SourceType == 2 {
			return "https://www.bilibili.com/cheese/play/ep" + *p.EpisodeID
		}
	}
	return "https://www.bilibili.com/video/" + p.BVID
}
func strptr(v string) *string { return &v }
func uintptr32(v int) *uint32 {
	if v <= 0 {
		return nil
	}
	n := uint32(v)
	return &n
}
func videoQuality(q int) string {
	m := map[int]string{16: "360P", 32: "480P", 64: "720P", 80: "1080P", 112: "1080P+", 116: "1080P60", 120: "4K", 125: "HDR", 126: "杜比视界", 127: "8K"}
	if v := m[q]; v != "" {
		return v
	}
	return strconv.Itoa(q) + "P"
}
func audioQuality(q int) string {
	m := map[int]string{30216: "64K", 30232: "132K", 30280: "192K", 30250: "杜比全景声", 30251: "Hi-Res无损", 30255: "杜比全景声"}
	if v := m[q]; v != "" {
		return v
	}
	return fmt.Sprintf("%d", q)
}
func videoCodec(id int, name string) string {
	switch id {
	case 7:
		return "AVC/H.264"
	case 12:
		return "HEVC/H.265"
	case 13:
		return "AV1"
	}
	return name
}
