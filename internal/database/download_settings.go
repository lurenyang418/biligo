package database

import (
	"context"
	"encoding/json"
	"fmt"

	"biligo/internal/downloader"
)

const (
	parallelEnabledKey  = "parallel_download_enabled"
	parallelThreadsKey  = "parallel_download_threads"
	downloadVideosKey   = "concurrent_video"
	downloadPagesKey    = "concurrent_page"
	concurrentLimitKey  = "concurrent_limit"
	MaxConcurrentVideos = 10
	MaxConcurrentPages  = 10
)

type DownloadSettings struct {
	Parallel bool
	Threads  int
	Videos   int
	Pages    int

	ParallelConfigured bool
}

func (s DownloadSettings) Workers() int {
	if !s.Parallel {
		return 1
	}
	return s.Threads
}

func downloadSetting(key string) bool {
	return key == parallelEnabledKey || key == parallelThreadsKey || key == downloadVideosKey || key == downloadPagesKey
}

func validateDownloadSetting(key string, raw []byte) error {
	if key == parallelEnabledKey {
		var enabled *bool
		if json.Unmarshal(raw, &enabled) == nil && enabled != nil {
			return nil
		}
		return fmt.Errorf("%w: 并行下载开关必须是布尔值", ErrSettingValue)
	}
	limit := 32
	if key == downloadVideosKey {
		limit = MaxConcurrentVideos
	} else if key == downloadPagesKey {
		limit = MaxConcurrentPages
	}
	var n *int
	if json.Unmarshal(raw, &n) != nil || n == nil || *n < 1 || *n > limit {
		return fmt.Errorf("%w: %s 必须在 1 到 %d 之间", ErrSettingValue, key, limit)
	}
	return nil
}

// The same expressions drive the settings response and the atomic task claim.
// Legacy limits are clamped to the values the UI and worker support.
const downloadLimitsSQL = `SELECT
	min(10,max(1,coalesce(
	 (SELECT CASE WHEN json_valid(value_json) THEN CASE WHEN json_type(value_json)='integer' THEN CAST(value_json AS INTEGER) END END FROM config_items WHERE key_name='concurrent_video'),
	 (SELECT CASE WHEN json_valid(value_json) THEN CASE WHEN json_type(value_json,'$.video')='integer' THEN json_extract(value_json,'$.video') END END FROM config_items WHERE key_name='concurrent_limit'),
	 2
	))) AS videos,
	min(10,max(1,coalesce(
	 (SELECT CASE WHEN json_valid(value_json) THEN CASE WHEN json_type(value_json)='integer' THEN CAST(value_json AS INTEGER) END END FROM config_items WHERE key_name='concurrent_page'),
	 (SELECT CASE WHEN json_valid(value_json) THEN CASE WHEN json_type(value_json,'$.page')='integer' THEN json_extract(value_json,'$.page') END END FROM config_items WHERE key_name='concurrent_limit'),
	 1
	))) AS pages`

func (db *DB) DownloadSettings(ctx context.Context) (DownloadSettings, error) {
	settings := DownloadSettings{Parallel: true, Threads: downloader.DefaultWorkers}
	var legacy, enabled, threads []byte
	err := db.SQL.QueryRowContext(ctx, `SELECT videos,pages,
		(SELECT value_json FROM config_items WHERE key_name='concurrent_limit'),
		(SELECT value_json FROM config_items WHERE key_name='parallel_download_enabled'),
		(SELECT value_json FROM config_items WHERE key_name='parallel_download_threads')
		FROM (`+downloadLimitsSQL+`)`).Scan(&settings.Videos, &settings.Pages, &legacy, &enabled, &threads)
	if err != nil {
		return settings, err
	}
	if len(legacy) > 0 {
		var config struct {
			Parallel *struct {
				Enabled *bool `json:"enabled"`
				Threads *int  `json:"threads"`
			} `json:"parallel_download"`
			Download *struct {
				Enable      *bool `json:"enable"`
				Concurrency *int  `json:"concurrency"`
			} `json:"download"`
		}
		if json.Unmarshal(legacy, &config) == nil {
			if config.Parallel != nil {
				settings.applyParallel(config.Parallel.Enabled, config.Parallel.Threads)
			} else if config.Download != nil {
				settings.applyParallel(config.Download.Enable, config.Download.Concurrency)
			}
		}
	}
	var enabledValue *bool
	var threadsValue *int
	if len(enabled) > 0 && validateDownloadSetting(parallelEnabledKey, enabled) == nil {
		_ = json.Unmarshal(enabled, &enabledValue)
	}
	if len(threads) > 0 && validateDownloadSetting(parallelThreadsKey, threads) == nil {
		_ = json.Unmarshal(threads, &threadsValue)
	}
	settings.applyParallel(enabledValue, threadsValue)
	return settings, nil
}

func (s *DownloadSettings) applyParallel(enabled *bool, threads *int) {
	if enabled != nil {
		s.Parallel = *enabled
	}
	if threads != nil {
		s.Threads = min(32, max(1, *threads))
	}
	s.ParallelConfigured = s.ParallelConfigured || enabled != nil || threads != nil
}
