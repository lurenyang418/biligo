package config

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Address                string
	DataDir                string
	DBPath                 string
	MediaDir               string
	LogLevel               slog.Level
	AuthToken              string
	FavoriteScanInterval   time.Duration
	ScanIntervalOverride   bool
	FavoriteAutoDownload   bool
	CollectionAutoDownload bool
	WatchLaterAutoDownload bool
	SubmissionAutoDownload bool
	BangumiAutoDownload    bool
	PugvAutoDownload       bool
}

func Load() (Config, error) {
	dataDir := envOr("BILIGO_DATA_DIR", "./data")
	mediaDir := envOr("BILIGO_MEDIA_DIR", "./media")
	dbPath := envOr("BILIGO_DB_PATH", filepath.Join(dataDir, "data.sqlite"))
	level, err := parseLevel(envOr("BILIGO_LOG_LEVEL", "info"))
	if err != nil {
		return Config{}, err
	}
	interval, err := time.ParseDuration(envOr("BILIGO_FAVORITE_SCAN_INTERVAL", "20m"))
	intervalOverride := os.Getenv("BILIGO_FAVORITE_SCAN_INTERVAL") != ""
	if err != nil || interval < 0 || interval > 0 && interval < time.Second {
		return Config{}, fmt.Errorf("BILIGO_FAVORITE_SCAN_INTERVAL must be 0 or a duration of at least 1s")
	}
	autoDownload, err := strconv.ParseBool(envOr("BILIGO_FAVORITE_AUTO_DOWNLOAD", "true"))
	if err != nil {
		return Config{}, fmt.Errorf("BILIGO_FAVORITE_AUTO_DOWNLOAD must be true or false")
	}

	watchLaterAutoDownload, err := strconv.ParseBool(envOr("BILIGO_WATCH_LATER_AUTO_DOWNLOAD", "true"))
	if err != nil {
		return Config{}, fmt.Errorf("BILIGO_WATCH_LATER_AUTO_DOWNLOAD must be true or false")
	}

	collectionAutoDownload, err := strconv.ParseBool(envOr("BILIGO_COLLECTION_AUTO_DOWNLOAD", "true"))
	if err != nil {
		return Config{}, fmt.Errorf("BILIGO_COLLECTION_AUTO_DOWNLOAD must be true or false")
	}

	submissionAutoDownload, err := strconv.ParseBool(envOr("BILIGO_SUBMISSION_AUTO_DOWNLOAD", "true"))
	if err != nil {
		return Config{}, fmt.Errorf("BILIGO_SUBMISSION_AUTO_DOWNLOAD must be true or false")
	}

	pugvAutoDownload, err := strconv.ParseBool(envOr("BILIGO_PUGV_AUTO_DOWNLOAD", "true"))
	if err != nil {
		return Config{}, fmt.Errorf("BILIGO_PUGV_AUTO_DOWNLOAD must be true or false")
	}
	bangumiAutoDownload, err := strconv.ParseBool(envOr("BILIGO_BANGUMI_AUTO_DOWNLOAD", "true"))
	if err != nil {
		return Config{}, fmt.Errorf("BILIGO_BANGUMI_AUTO_DOWNLOAD must be true or false")
	}

	if err := os.MkdirAll(filepath.Dir(dbPath), 0o750); err != nil {
		return Config{}, fmt.Errorf("create database directory: %w", err)
	}
	if err := os.MkdirAll(mediaDir, 0o750); err != nil {
		return Config{}, fmt.Errorf("create media directory: %w", err)
	}
	return Config{
		Address:                envOr("BILIGO_ADDR", "0.0.0.0:2233"),
		DataDir:                dataDir,
		DBPath:                 dbPath,
		MediaDir:               mediaDir,
		LogLevel:               level,
		AuthToken:              os.Getenv("BILIGO_AUTH_TOKEN"),
		FavoriteScanInterval:   interval,
		ScanIntervalOverride:   intervalOverride,
		FavoriteAutoDownload:   autoDownload,
		CollectionAutoDownload: collectionAutoDownload,
		WatchLaterAutoDownload: watchLaterAutoDownload,
		SubmissionAutoDownload: submissionAutoDownload,
		BangumiAutoDownload:    bangumiAutoDownload,
		PugvAutoDownload:       pugvAutoDownload,
	}, nil
}

func envOr(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok && value != "" {
		return value
	}
	return fallback
}

func parseLevel(value string) (slog.Level, error) {
	switch strings.ToLower(value) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("invalid BILIGO_LOG_LEVEL %q", value)
	}
}
