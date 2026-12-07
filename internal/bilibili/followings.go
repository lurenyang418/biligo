package bilibili

import (
	"context"
	"net/url"
	"strconv"
)

type OfficialVerification struct {
	Type int32  `json:"type"`
	Desc string `json:"desc"`
}

type Following struct {
	MID      int64                 `json:"mid"`
	Name     string                `json:"name"`
	Face     string                `json:"face"`
	Sign     string                `json:"sign"`
	Official *OfficialVerification `json:"official_verify,omitempty"`
}

func (c *Client) Followings(ctx context.Context, cred Credential) ([]Following, error) {
	uid, err := strconv.ParseInt(cred.DedeUserID, 10, 64)
	if err != nil || uid <= 0 || !cred.Complete() {
		return nil, ErrCredential
	}
	result := []Following{}
	seen := make(map[int64]bool)
	const size = 50
	for page := 1; ; page++ {
		var data struct {
			Total *int64 `json:"total"`
			List  *[]struct {
				MID      int64                 `json:"mid"`
				Name     string                `json:"uname"`
				Face     string                `json:"face"`
				Sign     string                `json:"sign"`
				Official *OfficialVerification `json:"official_verify"`
			} `json:"list"`
		}
		query := url.Values{"vmid": {strconv.FormatInt(uid, 10)}, "pn": {strconv.Itoa(page)}, "ps": {"50"}}
		if err := c.get(ctx, "/x/relation/followings", query, cred, &data); err != nil {
			return nil, err
		}
		if data.List == nil {
			if data.Total != nil && *data.Total == 0 {
				return result, nil
			}
			return nil, ErrUpstream
		}
		before := len(result)
		for _, item := range *data.List {
			if item.MID > 0 && item.Name != "" && !seen[item.MID] {
				seen[item.MID] = true
				result = append(result, Following(item))
			}
		}
		if len(*data.List) < size || data.Total != nil && int64(page)*size >= *data.Total {
			return result, nil
		}
		if len(result) == before {
			return nil, ErrUpstream
		}
	}
}
