package bilibili

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type SubtitleCue struct {
	From    float64 `json:"from"`
	To      float64 `json:"to"`
	Content string  `json:"content"`
}

type SubtitleTrack struct {
	Language string
	Cues     []SubtitleCue
}

type subtitleListing struct {
	Language string `json:"lan"`
	URL      string `json:"subtitle_url"`
}

// SubtitleURLs returns validated subtitle tracks without downloading their cue data.
func (c *Client) SubtitleURLs(ctx context.Context, cred Credential, id string, cid int64) ([]SubtitleTrackURL, error) {
	var data struct {
		Subtitle struct {
			Tracks []subtitleListing `json:"subtitles"`
		} `json:"subtitle"`
	}
	if err := c.playerMetadata(ctx, cred, id, cid, &data); err != nil {
		return nil, err
	}
	result := make([]SubtitleTrackURL, 0, len(data.Subtitle.Tracks))
	for _, track := range data.Subtitle.Tracks {
		address := strings.TrimSpace(track.URL)
		if strings.HasPrefix(address, "//") {
			address = "https:" + address
		}
		if !MediaURLAllowed(address) {
			continue
		}
		result = append(result, SubtitleTrackURL{Language: track.Language, URL: address})
	}
	return result, nil
}

type SubtitleTrackURL struct{ Language, URL string }

func (c *Client) Subtitles(ctx context.Context, cred Credential, id string, cid int64, allowAI bool, languages string) ([]SubtitleTrack, error) {
	var data struct {
		Subtitle struct {
			Tracks []subtitleListing `json:"subtitles"`
		} `json:"subtitle"`
	}
	if err := c.playerMetadata(ctx, cred, id, cid, &data); err != nil {
		return nil, err
	}
	var tracks []SubtitleTrack
	for _, listing := range selectSubtitleTracks(data.Subtitle.Tracks, allowAI, languages) {
		cues, err := c.subtitleCues(ctx, listing.URL)
		if err != nil {
			return nil, err
		}
		tracks = append(tracks, SubtitleTrack{Language: listing.Language, Cues: cues})
	}
	return tracks, nil
}

type PlayerChapter struct {
	From  int64  `json:"from"`
	To    int64  `json:"to"`
	Title string `json:"content"`
}

func (c *Client) Chapters(ctx context.Context, cred Credential, id string, cid int64) ([]PlayerChapter, error) {
	var data struct {
		Points []PlayerChapter `json:"view_points"`
	}
	err := c.playerMetadata(ctx, cred, id, cid, &data)
	return data.Points, err
}

func (c *Client) playerMetadata(ctx context.Context, cred Credential, id string, cid int64, data any) error {

	query, err := videoQuery(id)
	if err != nil || cid <= 0 {
		return ErrInvalidID
	}
	if query.Has("bvid") {
		detail, err := c.Video(ctx, cred, id)
		if err != nil {
			return err
		}
		if detail.BVID != id {
			return ErrUpstream
		}
		query.Set("aid", strconv.FormatInt(detail.AID, 10))
	}
	query.Set("cid", strconv.FormatInt(cid, 10))
	key, err := c.wbiKey(ctx, cred)
	if err != nil {
		return err
	}
	return c.get(ctx, "/x/player/wbi/v2", signWBI(query, key, time.Now()), cred, data)
}

func selectSubtitleTracks(tracks []subtitleListing, allowAI bool, languages string) []subtitleListing {
	var manual, ai []subtitleListing
	seen := make(map[string]bool)
	for _, track := range tracks {
		track.Language = strings.TrimSpace(track.Language)
		tag := track.Language
		if len(tag) == 0 || len(tag) > 45 || strings.IndexFunc(tag, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-')
		}) >= 0 {
			continue
		}
		track.URL = strings.TrimSpace(track.URL)
		switch {
		case strings.HasPrefix(track.URL, "//"):
			track.URL = "https:" + track.URL
		case strings.HasPrefix(track.URL, "http://"):
			track.URL = "https://" + strings.TrimPrefix(track.URL, "http://")
		}
		if !MediaURLAllowed(track.URL) {
			continue
		}
		if strings.HasPrefix(strings.ToLower(tag), "ai-") || strings.Contains(track.URL, "/ai_subtitle/") {
			ai = append(ai, track)
		} else if lang := NormalizeSubtitleLanguage(tag); !seen[lang] {
			seen[lang] = true
			manual = append(manual, track)
		}
	}
	if !allowAI {
		return manual
	}
	primary, secondary, _ := strings.Cut(languages, "+")
	appendTrack := func(language string) bool {
		if language == "" {
			return false
		}
		if seen[language] {
			return true
		}
		for _, candidate := range ai {
			if NormalizeSubtitleLanguage(candidate.Language) == language {
				seen[language] = true
				manual = append(manual, candidate)
				return true
			}
		}
		return false
	}
	if !appendTrack(NormalizeSubtitleLanguage(primary)) {
		appendTrack("zh-cn")
	}
	appendTrack(NormalizeSubtitleLanguage(secondary))
	return manual
}

func NormalizeSubtitleLanguage(language string) string {
	language = strings.ToLower(strings.TrimSpace(language))
	language = strings.TrimPrefix(language, "ai-")
	switch language {
	case "zh", "zh-cn", "zh-hans", "cmn-hans":
		return "zh-cn"
	case "en", "en-us", "en-gb":
		return "en"
	case "ja", "ja-jp", "jp":
		return "ja"
	case "ko", "ko-kr", "kr":
		return "ko"
	default:
		return language
	}
}

func (c *Client) subtitleCues(ctx context.Context, address string) ([]SubtitleCue, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, ErrUpstream
	}
	req.Header.Set("Referer", webOrigin+"/")
	// The CDN request carries no account cookies. The client does not follow redirects.
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, ErrUpstream
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("字幕文件返回 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(body) > maxResponse {
		return nil, ErrUpstream
	}
	var data struct {
		Body *[]SubtitleCue `json:"body"`
	}
	if json.Unmarshal(body, &data) != nil || data.Body == nil {
		return nil, ErrUpstream
	}
	return *data.Body, nil
}
