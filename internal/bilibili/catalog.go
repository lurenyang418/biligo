package bilibili

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
)

type User struct {
	ID       int64  `json:"mid"`
	Name     string `json:"uname"`
	Avatar   string `json:"face"`
	LoggedIn *bool  `json:"isLogin"`
}

func (c *Client) CurrentUser(ctx context.Context, cred Credential) (User, error) {
	var user User
	if !cred.Complete() {
		return user, ErrCredential
	}
	err := c.get(ctx, "/x/web-interface/nav", nil, cred, &user)
	if err == nil && (user.ID <= 0 || user.LoggedIn != nil && !*user.LoggedIn) {
		err = ErrCredential
	}
	return user, err
}

type FavoriteFolder struct {
	ID         int64  `json:"id"`
	FID        int64  `json:"fid"`
	Title      string `json:"title"`
	MediaCount int32  `json:"media_count"`
}

func (c *Client) FavoriteFolders(ctx context.Context, cred Credential, uid int64) ([]FavoriteFolder, error) {
	if uid == 0 {
		if !cred.Complete() {
			return nil, ErrCredential
		}
		uid, _ = strconv.ParseInt(cred.DedeUserID, 10, 64)
		if uid <= 0 {
			return nil, ErrCredential
		}
	}
	if uid < 0 {
		return nil, ErrInvalidID
	}
	var data struct {
		List []FavoriteFolder `json:"list"`
	}
	err := c.get(ctx, "/x/v3/fav/folder/created/list-all", url.Values{"up_mid": {strconv.FormatInt(uid, 10)}}, cred, &data)
	if data.List == nil {
		data.List = []FavoriteFolder{}
	}
	return data.List, err
}

func (c *Client) Favorite(ctx context.Context, cred Credential, id int64) (FavoriteFolder, error) {
	var folder FavoriteFolder
	if id <= 0 {
		return folder, ErrInvalidID
	}
	err := c.get(ctx, "/x/v3/fav/folder/info", url.Values{"media_id": {strconv.FormatInt(id, 10)}}, cred, &folder)
	if err == nil && folder.ID <= 0 {
		err = ErrUpstream
	}
	return folder, err
}

type FavoriteVideo struct {
	ID          int64  `json:"id"`
	BVID        string `json:"bvid"`
	Type        int    `json:"type"`
	Title       string `json:"title"`
	Cover       string `json:"cover"`
	Duration    int    `json:"duration"`
	FavoritedAt int64  `json:"fav_time"`
	CreatedAt   int64  `json:"ctime"`
	PublishedAt int64  `json:"pubtime"`
	SeasonID    string `json:"-"`
}
type FavoritePage struct {
	Videos     []FavoriteVideo
	More       bool
	NextOffset string
}

func (c *Client) FavoriteVideos(ctx context.Context, cred Credential, id int64, page int) (FavoritePage, error) {
	result := FavoritePage{Videos: []FavoriteVideo{}}
	if id <= 0 || page <= 0 {
		return result, ErrInvalidID
	}
	var data struct {
		Medias []json.RawMessage `json:"medias"`
		More   *bool             `json:"has_more"`
	}
	query := url.Values{"media_id": {strconv.FormatInt(id, 10)}, "pn": {strconv.Itoa(page)}, "ps": {"20"},
		"order": {"mtime"}, "type": {"0"}, "tid": {"0"}, "platform": {"web"}}
	if err := c.get(ctx, "/x/v3/fav/resource/list", query, cred, &data); err != nil {
		return result, err
	}
	if len(data.Medias) == 0 {
		return result, nil
	}
	if data.More == nil {
		return result, ErrUpstream
	}
	result.More = *data.More
	for _, raw := range data.Medias {
		var meta struct {
			Type int `json:"type"`
		}
		if err := json.Unmarshal(raw, &meta); err != nil {
			return result, ErrUpstream
		}
		if meta.Type == 21 || meta.Type == 24 {
			continue
		}
		var video FavoriteVideo
		if err := json.Unmarshal(raw, &video); err != nil {
			return result, ErrUpstream
		}
		result.Videos = append(result.Videos, video)
	}
	return result, nil
}

func (c *Client) WatchLater(ctx context.Context, cred Credential) ([]FavoriteVideo, error) {
	if !cred.Complete() {
		return nil, ErrCredential
	}
	var data struct {
		List json.RawMessage `json:"list"`
	}
	if err := c.get(ctx, "/x/v2/history/toview", nil, cred, &data); err != nil {
		return nil, err
	}
	var list []struct {
		BVID        string          `json:"bvid"`
		Title       string          `json:"title"`
		Duration    json.RawMessage `json:"duration"`
		AddedAt     int64           `json:"add_at"`
		PublishedAt int64           `json:"pubdate"`
		State       int             `json:"state"`
	}
	if len(data.List) == 0 || json.Unmarshal(data.List, &list) != nil {
		return nil, ErrUpstream
	}
	result := make([]FavoriteVideo, 0, len(list))
	for _, item := range list {
		if item.State != 0 {
			continue
		}
		if item.BVID == "" {
			return nil, ErrUpstream
		}
		result = append(result, FavoriteVideo{BVID: item.BVID, Title: item.Title,
			Duration: parseSourceDuration(item.Duration), FavoritedAt: item.AddedAt, PublishedAt: item.PublishedAt})
	}
	return result, nil
}

// Watch Later can return seconds as a number or a clock string.
func parseSourceDuration(raw json.RawMessage) int {
	var seconds int
	if json.Unmarshal(raw, &seconds) == nil {
		return seconds
	}
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return 0
	}
	parts := strings.Split(strings.TrimSpace(value), ":")
	if len(parts) > 3 {
		return 0
	}
	for _, part := range parts {
		n, err := strconv.ParseInt(part, 10, 32)
		if err != nil || n < 0 || (int64(seconds)*60+n) > 1<<31-1 {
			return 0
		}
		seconds = seconds*60 + int(n)
	}
	return seconds
}

type Page struct {
	CID       int64  `json:"cid"`
	Index     int    `json:"page"`
	Name      string `json:"part"`
	Duration  int    `json:"duration"`
	Image     string `json:"first_frame"`
	Dimension struct {
		Height *int `json:"height"`
		Width  *int `json:"width"`
	} `json:"dimension"`
}

type Video struct {
	AID         int64      `json:"aid"`
	BVID        string     `json:"bvid"`
	Title       string     `json:"title"`
	Cover       string     `json:"pic"`
	Description string     `json:"desc"`
	CreatedAt   int64      `json:"ctime"`
	PublishedAt int64      `json:"pubdate"`
	Duration    int        `json:"duration"`
	Pages       []Page     `json:"pages"`
	UGCSeason   *UGCSeason `json:"ugc_season"`
	Owner       struct {
		ID   int64  `json:"mid"`
		Face string `json:"face"`
		Name string `json:"name"`
	} `json:"owner"`
	Category int32 `json:"copyright"`
	Charge   bool  `json:"is_upower_exclusive"`
}

func ValidBVID(id string) bool {
	return strings.HasPrefix(id, "BV") && len(id) == 12 &&
		strings.IndexFunc(id, func(r rune) bool { return r < '0' || r > '9' && r < 'A' || r > 'Z' && r < 'a' || r > 'z' }) == -1
}

func videoQuery(id string) (url.Values, error) {
	if ValidBVID(id) {
		return url.Values{"bvid": {id}}, nil
	}
	if aid, err := strconv.ParseInt(strings.TrimPrefix(id, "av"), 10, 64); err == nil && aid > 0 {
		return url.Values{"aid": {strconv.FormatInt(aid, 10)}}, nil
	}
	return nil, ErrInvalidID
}

func (c *Client) Video(ctx context.Context, cred Credential, id string) (Video, error) {
	var result Video
	query, err := videoQuery(id)
	if err != nil {
		return result, err
	}
	err = c.get(ctx, "/x/web-interface/view", query, cred, &result)
	if err == nil && (result.AID <= 0 || result.BVID == "") {
		err = ErrUpstream
	}
	return result, err
}

func (c *Client) Pages(ctx context.Context, cred Credential, id string) ([]Page, error) {
	query, err := videoQuery(id)
	if err != nil {
		return nil, err
	}
	var result []Page
	err = c.get(ctx, "/x/player/pagelist", query, cred, &result)
	return result, err
}
