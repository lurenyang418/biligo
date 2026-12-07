package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

type FavoritePolicy struct {
	Blacklist       []string `json:"blacklist_keywords"`
	Whitelist       []string `json:"whitelist_keywords"`
	CaseSensitive   bool     `json:"case_sensitive"`
	MinDuration     *int     `json:"min_duration_seconds,omitempty"`
	MaxDuration     *int     `json:"max_duration_seconds,omitempty"`
	PublishedAfter  *string  `json:"published_after,omitempty"`
	PublishedBefore *string  `json:"published_before,omitempty"`
}

type FavoriteMatcher struct {
	policy       FavoritePolicy
	black, white []*regexp.Regexp
}

func (p FavoritePolicy) Matcher() (FavoriteMatcher, error) {
	m := FavoriteMatcher{policy: p}
	if p.MinDuration != nil && *p.MinDuration < 0 || p.MaxDuration != nil && *p.MaxDuration < 0 ||
		p.MinDuration != nil && p.MaxDuration != nil && *p.MinDuration > *p.MaxDuration {
		return m, errors.New("视频时长筛选范围无效")
	}
	for _, day := range []*string{p.PublishedAfter, p.PublishedBefore} {
		if day != nil {
			if _, err := time.Parse(time.DateOnly, *day); err != nil {
				return m, errors.New("投稿日期格式必须为 YYYY-MM-DD")
			}
		}
	}
	if p.PublishedAfter != nil && p.PublishedBefore != nil && *p.PublishedAfter > *p.PublishedBefore {
		return m, errors.New("投稿日期筛选范围无效")
	}
	for _, list := range []struct {
		values []string
		target *[]*regexp.Regexp
	}{{p.Blacklist, &m.black}, {p.Whitelist, &m.white}} {
		if len(list.values) > 100 {
			return m, errors.New("关键词列表最多支持 100 条")
		}
		for _, pattern := range list.values {
			if len(pattern) > 512 || strings.TrimSpace(pattern) == "" {
				return m, errors.New("关键词不能为空且最多 512 字节")
			}
			if !p.CaseSensitive {
				pattern = "(?i:" + pattern + ")"
			}
			re, err := regexp.Compile(pattern)
			if err != nil {
				return m, fmt.Errorf("关键词正则无效: %w", err)
			}
			*list.target = append(*list.target, re)
		}
	}
	return m, nil
}

func (m FavoriteMatcher) Allows(title string, duration int, published int64) bool {
	for _, re := range m.black {
		if re.MatchString(title) {
			return false
		}
	}
	if len(m.white) != 0 {
		found := false
		for _, re := range m.white {
			if re.MatchString(title) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	p := m.policy
	if p.MinDuration != nil && duration < *p.MinDuration || p.MaxDuration != nil && duration > *p.MaxDuration {
		return false
	}
	if p.PublishedAfter != nil || p.PublishedBefore != nil {
		if published <= 0 {
			return false
		}
		day := time.Unix(published, 0).In(time.FixedZone("UTC+8", 8*60*60)).Format(time.DateOnly)
		if p.PublishedAfter != nil && day < *p.PublishedAfter || p.PublishedBefore != nil && day > *p.PublishedBefore {
			return false
		}
	}
	return true
}

func policyList(raw []byte) ([]string, error) {
	result := []string{}
	if len(raw) == 0 {
		return result, nil
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	if result == nil {
		result = []string{}
	}
	return result, nil
}
func policyJSON(values []string) string {
	if values == nil {
		values = []string{}
	}
	raw, _ := json.Marshal(values)
	return string(raw)
}

func (db *DB) ReadSourcePolicy(ctx context.Context, kind ScanSourceKind, id int32) (FavoritePolicy, error) {
	p := FavoritePolicy{}
	var black, white, legacy []byte
	var mode *string
	err := db.SQL.QueryRowContext(ctx, `SELECT blacklist_keywords,whitelist_keywords,keyword_filters,keyword_filter_mode,
		keyword_case_sensitive,min_duration_seconds,max_duration_seconds,published_after,published_before
		FROM `+kind.table()+` WHERE id=?`+kind.sourceScope(), id).Scan(&black, &white, &legacy, &mode, &p.CaseSensitive, &p.MinDuration, &p.MaxDuration, &p.PublishedAfter, &p.PublishedBefore)
	if err != nil {
		return p, err
	}
	if black == nil && white == nil {
		p.CaseSensitive = true
		values, err := policyList(legacy)
		if mode != nil && *mode == "whitelist" {
			p.Whitelist = values
			p.Blacklist = []string{}
		} else {
			p.Blacklist = values
			p.Whitelist = []string{}
		}
		return p, err
	}
	p.Blacklist, err = policyList(black)
	if err != nil {
		return p, err
	}
	p.Whitelist, err = policyList(white)
	return p, err
}

func (db *DB) SetSourcePolicy(ctx context.Context, kind ScanSourceKind, id int32, p FavoritePolicy) error {
	if db.ReadOnly {
		return ErrCatalogReadOnly
	}
	return writeSourcePolicy(ctx, db.SQL, kind, id, p)
}
func writeSourcePolicy(ctx context.Context, db catalogExecer, kind ScanSourceKind, id int32, p FavoritePolicy) error {
	result, err := db.ExecContext(ctx, `UPDATE `+kind.table()+` SET blacklist_keywords=?,whitelist_keywords=?,keyword_case_sensitive=?,
		min_duration_seconds=?,max_duration_seconds=?,published_after=?,published_before=? WHERE id=?`+kind.sourceScope(),
		policyJSON(p.Blacklist), policyJSON(p.Whitelist), p.CaseSensitive, p.MinDuration, p.MaxDuration, p.PublishedAfter, p.PublishedBefore, id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return sql.ErrNoRows
	}
	return err
}
