package bilibili

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"google.golang.org/protobuf/encoding/protowire"
)

type DanmakuElement struct {
	ID       string
	Progress int64
	Mode     int
	Color    uint32
	Text     string
	SentAt   int64
}

func (c *Client) Danmaku(ctx context.Context, cred Credential, aid, cid int64, duration int, startMS, endMS int64) ([]DanmakuElement, error) {
	if aid <= 0 || cid <= 0 || duration < 0 || startMS < 0 || endMS < startMS {
		return nil, ErrInvalidID
	}
	const segmentSeconds = 360
	const segmentMS = segmentSeconds * 1000
	first, last := 1, max(1, 1+(duration-1)/segmentSeconds)
	if endMS > startMS {
		first = int(startMS/segmentMS) + 1
		last = min(last, int((endMS-1)/segmentMS)+1)
	}
	var result []DanmakuElement
	for index := first; index <= last; index++ {
		items, err := c.danmakuSegment(ctx, cred, aid, cid, index)
		if err != nil {
			return nil, fmt.Errorf("弹幕分段 %d: %w", index, err)
		}
		result = append(result, items...)
	}
	slices.SortStableFunc(result, func(a, b DanmakuElement) int { return int(a.Progress - b.Progress) })
	return result, nil
}

func (c *Client) danmakuSegment(ctx context.Context, cred Credential, aid, cid int64, index int) ([]DanmakuElement, error) {
	select {
	case c.ready <- struct{}{}:
		defer func() { <-c.ready }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	query := url.Values{
		"type": {"1"}, "oid": {strconv.FormatInt(cid, 10)},
		"pid": {strconv.FormatInt(aid, 10)}, "segment_index": {strconv.Itoa(index)},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiOrigin+"/x/v2/dm/web/seg.so?"+query.Encode(), nil)
	if err != nil {
		return nil, ErrUpstream
	}
	req.Header.Set("Accept", "application/octet-stream")
	req.Header.Set("Referer", webOrigin+"/")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	if err := cred.setCookies(req); err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, ErrUpstream
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusPreconditionFailed {
		return nil, ErrRestricted
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w (HTTP %d)", ErrUpstream, resp.StatusCode)
	}
	contentType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || contentType != "application/octet-stream" && contentType != "application/x-protobuf" {
		return nil, ErrUpstream
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(raw) > maxResponse {
		return nil, ErrUpstream
	}
	var items []DanmakuElement
	for len(raw) > 0 {
		num, typ, n := protowire.ConsumeTag(raw)
		if n < 0 {
			return nil, ErrUpstream
		}
		raw = raw[n:]
		if num == 1 && typ == protowire.BytesType {
			var item []byte
			item, n = protowire.ConsumeBytes(raw)
			if n >= 0 {
				entry, err := decodeDanmakuElement(item)
				if err != nil {
					return nil, err
				}
				if entry.Progress >= 0 && entry.Text != "" {
					items = append(items, entry)
				}
			}
		} else {
			n = protowire.ConsumeFieldValue(num, typ, raw)
		}
		if n < 0 {
			return nil, ErrUpstream
		}
		raw = raw[n:]
	}
	return items, nil
}

func decodeDanmakuElement(raw []byte) (DanmakuElement, error) {
	var entry DanmakuElement
	var id uint64
	for len(raw) > 0 {
		num, typ, n := protowire.ConsumeTag(raw)
		if n < 0 {
			return entry, ErrUpstream
		}
		raw = raw[n:]
		switch typ {
		case protowire.VarintType:
			var value uint64
			value, n = protowire.ConsumeVarint(raw)
			switch num {
			case 1:
				id = value
			case 2:
				entry.Progress = int64(int32(value))
			case 3:
				entry.Mode = int(value)
			case 5:
				entry.Color = uint32(value)
			case 8:
				entry.SentAt = int64(value)
			}
		case protowire.BytesType:
			var value []byte
			value, n = protowire.ConsumeBytes(raw)
			switch num {
			case 7:
				entry.Text = string(value)
			case 12:
				entry.ID = string(value)
			}
		default:
			n = protowire.ConsumeFieldValue(num, typ, raw)
		}
		if n < 0 {
			return entry, ErrUpstream
		}
		raw = raw[n:]
	}
	if entry.ID == "" && id > 0 {
		entry.ID = strconv.FormatUint(id, 10)
	}
	return entry, nil
}
