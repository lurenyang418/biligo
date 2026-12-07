package bilibili

import (
	"context"
	"crypto/md5" // WBI uses MD5 as its request signature format.
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

// Indexes used by the upstream WBI parameter signature.
var wbiKeyIndexes = [...]int{
	46, 47, 18, 2, 53, 8, 23, 32, 15, 50, 10, 31, 58, 3, 45, 35,
	27, 43, 5, 49, 33, 9, 42, 19, 29, 28, 14, 39, 12, 38, 41, 13,
}

var ErrNoStreams = errors.New("B 站未返回可用媒体流")

type Rendition struct {
	Quality       int      `json:"id"`
	Codec         string   `json:"codecs"`
	CodecID       int      `json:"codecid"`
	MIMEType      string   `json:"mimeType"`
	Bandwidth     int64    `json:"bandwidth"`
	Height        int      `json:"height"`
	URL           string   `json:"baseUrl"`
	Backups       []string `json:"backupUrl"`
	LegacyURL     string   `json:"base_url"`
	LegacyBackups []string `json:"backup_url"`
}

func (r Rendition) URLs() []string {
	var result []string
	seen := make(map[string]bool)
	for _, group := range [][]string{{r.URL, r.LegacyURL}, r.Backups, r.LegacyBackups} {
		for _, address := range group {
			if strings.HasPrefix(address, "//") {
				address = "https:" + address
			}
			if !seen[address] && MediaURLAllowed(address) {
				seen[address] = true
				result = append(result, address)
			}
		}
	}
	return result
}

func MediaURLAllowed(address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.User != nil || u.Scheme != "https" || u.Port() != "" && u.Port() != "443" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, domain := range []string{"bilivideo.com", "bilivideo.cn", "bilibili.com", "hdslb.com"} {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

type PlayURLs struct {
	Video       []Rendition
	Audio       []Rendition
	Progressive []Rendition
}

func (c *Client) PlayURLs(ctx context.Context, cred Credential, id string, cid int64) (PlayURLs, error) {
	query, err := videoQuery(id)
	if err != nil || cid <= 0 {
		return PlayURLs{}, ErrInvalidID
	}
	if aid := query.Get("aid"); aid != "" {
		query.Del("aid")
		query.Set("avid", aid)
	}
	query.Set("cid", strconv.FormatInt(cid, 10))
	query.Set("qn", "127")
	query.Set("fnval", "4048")
	query.Set("fourk", "1")
	query.Set("otype", "json")
	key, err := c.wbiKey(ctx, cred)
	if err != nil {
		return PlayURLs{}, err
	}
	query = signWBI(query, key, time.Now())
	var data playURLResponse
	if err := c.get(ctx, "/x/player/wbi/playurl", query, cred, &data); err != nil {
		var rejected *APIError
		if errors.As(err, &rejected) && (rejected.Code == 87007 || rejected.Code == 87008) {
			return PlayURLs{}, ErrChargeAccess
		}
		return PlayURLs{}, err
	}
	return decodePlayURLs(data)
}

var ErrChargeAccess = errors.New("当前 B 站账号没有此充电视频的观看权限")

var ErrEpisodeAccess = errors.New("当前 B 站账号没有返回可下载的完整分集")

func (c *Client) BangumiPlayURLs(ctx context.Context, cred Credential, episode string, cid int64) (PlayURLs, error) {
	id := positiveNumericID(episode)
	if id == "" || cid <= 0 {
		return PlayURLs{}, ErrInvalidID
	}
	return c.episodePlayURLs(ctx, cred, "/pgc/player/web/playurl", "result", id, cid, "")
}

func (c *Client) PugvPlayURLs(ctx context.Context, cred Credential, bvid, episode string, cid int64) (PlayURLs, error) {
	aid, isAV := strings.CutPrefix(bvid, "av")
	aid = positiveNumericID(aid)
	id := positiveNumericID(episode)
	if !isAV || aid == "" || id == "" || cid <= 0 {
		return PlayURLs{}, ErrInvalidID
	}
	streams, err := c.episodePlayURLs(ctx, cred, "/pugv/player/web/playurl", "data", id, cid, aid)
	if errors.Is(err, ErrNoStreams) || err == nil && len(streams.Video) == 0 && len(streams.Progressive) == 0 {
		return PlayURLs{}, ErrEpisodeAccess
	}
	return streams, err
}

func (c *Client) episodePlayURLs(ctx context.Context, cred Credential, endpoint, field, id string, cid int64, aid string) (PlayURLs, error) {
	query := url.Values{"ep_id": {id}, "cid": {strconv.FormatInt(cid, 10)}, "qn": {"127"},
		"fnval": {"4048"}, "fourk": {"1"}, "otype": {"json"}}
	if aid != "" {
		query.Set("avid", aid)
	}
	var data struct {
		playURLResponse
		Preview json.RawMessage `json:"is_preview"`
	}
	err := c.getField(ctx, endpoint, query, cred, field, &data)
	if err != nil {
		var result *APIError
		if errors.As(err, &result) && (result.Code == -10403 || result.Code == -403) {
			return PlayURLs{}, ErrEpisodeAccess
		}
		return PlayURLs{}, err
	}
	preview := strings.TrimSpace(string(data.Preview))
	if preview != "" && preview != "null" && preview != "false" && preview != "0" && preview != `"0"` {
		return PlayURLs{}, ErrEpisodeAccess
	}
	return decodePlayURLs(data.playURLResponse)
}

type playURLResponse struct {
	Dash struct {
		Video []Rendition `json:"video"`
		Audio []Rendition `json:"audio"`
		Dolby struct {
			Audio []Rendition `json:"audio"`
		} `json:"dolby"`
		FLAC struct {
			Audio *Rendition `json:"audio"`
		} `json:"flac"`
	} `json:"dash"`
	DURL []struct {
		URL     string   `json:"url"`
		Backups []string `json:"backup_url"`
	} `json:"durl"`
	Voucher string `json:"v_voucher"`
}

func decodePlayURLs(data playURLResponse) (PlayURLs, error) {
	if data.Voucher != "" {
		return PlayURLs{}, ErrRestricted
	}
	audio := append(data.Dash.Audio, data.Dash.Dolby.Audio...)
	if data.Dash.FLAC.Audio != nil {
		audio = append(audio, *data.Dash.FLAC.Audio)
	}
	result := PlayURLs{Video: availableRenditions(data.Dash.Video), Audio: availableRenditions(audio)}
	// durl entries are ordered segments, not alternate URLs.
	for _, segment := range data.DURL {
		r := Rendition{URL: segment.URL, LegacyBackups: segment.Backups}
		if len(r.URLs()) == 0 {
			return PlayURLs{}, ErrNoStreams
		}
		result.Progressive = append(result.Progressive, r)
	}
	if len(result.Video) == 0 && len(result.Audio) == 0 && len(result.Progressive) == 0 {
		return PlayURLs{}, ErrNoStreams
	}
	return result, nil
}

func availableRenditions(streams []Rendition) []Rendition {
	var result []Rendition
	for _, stream := range streams {
		if len(stream.URLs()) != 0 {
			result = append(result, stream)
		}
	}
	return result
}

func (c *Client) wbiKey(ctx context.Context, cred Credential) (string, error) {
	var data struct {
		WBI struct {
			Image string `json:"img_url"`
			Extra string `json:"sub_url"`
		} `json:"wbi_img"`
	}
	if err := c.get(ctx, "/x/web-interface/nav", nil, cred, &data); err != nil {
		return "", err
	}
	key := wbiName(data.WBI.Image) + wbiName(data.WBI.Extra)
	if len(key) != 64 {
		return "", ErrUpstream
	}
	out := make([]byte, len(wbiKeyIndexes))
	for i, index := range wbiKeyIndexes {
		out[i] = key[index]
	}
	return string(out), nil
}

func wbiName(value string) string {
	u, err := url.Parse(value)
	if err != nil {
		return ""
	}
	file := path.Base(u.Path)
	stem := strings.TrimSuffix(file, path.Ext(file))
	if len(stem) != 32 {
		return ""
	}
	for _, ch := range stem {
		if !strings.ContainsRune("0123456789abcdefABCDEF", ch) {
			return ""
		}
	}
	return stem
}

func signWBI(values url.Values, key string, now time.Time) url.Values {
	clean := make(url.Values, len(values)+2)
	remove := strings.NewReplacer("!", "", "'", "", "(", "", ")", "", "*", "")
	for name, items := range values {
		for _, item := range items {
			clean.Add(name, remove.Replace(item))
		}
	}
	clean.Set("wts", strconv.FormatInt(now.Unix(), 10))
	message := strings.ReplaceAll(clean.Encode(), "+", "%20") + key
	clean.Set("w_rid", fmt.Sprintf("%x", md5.Sum([]byte(message))))
	return clean
}
