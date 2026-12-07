package bilibili

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

const passportOrigin = "https://passport.bilibili.com"

type QRCode struct {
	URL string `json:"url"`
	Key string `json:"qrcode_key"`
}

func (c *Client) GenerateQR(ctx context.Context) (QRCode, error) {
	var code QRCode
	_, err := c.getOnce(ctx, passportOrigin+"/x/passport-login/web/qrcode/generate", Credential{}, &code, nil)
	if err != nil {
		return QRCode{}, err
	}
	u, err := url.Parse(code.URL)
	if err != nil || u.Scheme != "https" || u.User != nil || (u.Host != "bilibili.com" && !strings.HasSuffix(u.Host, ".bilibili.com")) ||
		code.Key == "" || len(code.Key) > 256 {
		return QRCode{}, ErrUpstream
	}
	return code, nil
}

func (c *Client) PollQR(ctx context.Context, key string) (string, Credential, error) {
	var data struct {
		Code         *int   `json:"code"`
		RefreshToken string `json:"refresh_token"`
	}
	var cookies []*http.Cookie
	query := url.Values{"qrcode_key": {key}}
	_, err := c.getOnce(ctx, passportOrigin+"/x/passport-login/web/qrcode/poll?"+query.Encode(), Credential{}, &data, &cookies)
	if err != nil {
		return "", Credential{}, err
	}
	if data.Code == nil {
		return "", Credential{}, ErrUpstream
	}
	switch *data.Code {
	case 86101:
		return "pending", Credential{}, nil
	case 86090:
		return "scanned", Credential{}, nil
	case 86038:
		return "expired", Credential{}, nil
	case 0:
	default:
		return "", Credential{}, &APIError{Code: *data.Code}
	}

	cred := Credential{ACTimeValue: data.RefreshToken}
	for _, cookie := range cookies {
		switch cookie.Name {
		case "SESSDATA":
			cred.Sessdata = cookie.Value
		case "bili_jct":
			cred.BiliJCT = cookie.Value
		case "DedeUserID":
			cred.DedeUserID = cookie.Value
		case "buvid3":
			cred.Buvid3 = cookie.Value
		case "buvid4":
			cred.Buvid4 = &cookie.Value
		case "DedeUserID__ckMd5":
			cred.DedeUserIDChecksum = &cookie.Value
		}
	}
	if cred.Buvid3 == "" {
		var device struct {
			ID        string `json:"b_3"`
			Secondary string `json:"b_4"`
		}
		if err := c.get(ctx, "/x/frontend/finger/spi", nil, Credential{}, &device); err != nil {
			return "", Credential{}, err
		}
		cred.Buvid3 = device.ID
		if cred.Buvid4 == nil && device.Secondary != "" {
			cred.Buvid4 = &device.Secondary
		}
	}
	if err := cred.Normalize(); err != nil {
		return "", Credential{}, err
	}
	return "confirmed", cred, nil
}
