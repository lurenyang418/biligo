package bilibili

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"strings"
)

type CoverImage struct {
	Extension string
	Body      []byte
}

func CoverURL(value string) string {
	value = strings.TrimSpace(value)
	switch {
	case strings.HasPrefix(value, "//"):
		value = "https:" + value
	case strings.HasPrefix(value, "http://"):
		value = "https://" + strings.TrimPrefix(value, "http://")
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" && u.Port() != "443" {
		return ""
	}
	u.Fragment, u.RawFragment = "", ""
	host := strings.ToLower(u.Hostname())
	for _, domain := range []string{"hdslb.com", "biliimg.com"} {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return u.String()
		}
	}
	return ""
}

func (c *Client) CoverImage(ctx context.Context, address string) (CoverImage, error) {
	address = CoverURL(address)
	if address == "" {
		return CoverImage{}, ErrInvalidID
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return CoverImage{}, ErrUpstream
	}
	req.Header.Set("Referer", webOrigin+"/")
	req.Header.Set("Accept", "image/jpeg,image/png,image/webp")
	resp, err := c.http.Do(req)
	if err != nil {
		return CoverImage{}, ErrUpstream
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return CoverImage{}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return CoverImage{}, ErrUpstream
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(body) > maxResponse {
		return CoverImage{}, ErrUpstream
	}
	var ext string
	switch http.DetectContentType(body) {
	case "image/jpeg":
		ext = ".jpg"
	case "image/png":
		ext = ".png"
	case "image/webp":
		ext = ".webp"
	default:
		return CoverImage{}, ErrUpstream
	}
	if ext == ".webp" {
		if len(body) < 20 || int64(binary.LittleEndian.Uint32(body[4:8]))+8 != int64(len(body)) {
			return CoverImage{}, ErrUpstream
		}
	} else if dimensions, _, err := image.DecodeConfig(bytes.NewReader(body)); err != nil || dimensions.Width <= 0 || dimensions.Height <= 0 {
		return CoverImage{}, ErrUpstream
	}

	return CoverImage{Extension: ext, Body: body}, nil
}
