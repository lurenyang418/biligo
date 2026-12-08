package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

const bootstrapVersion = "bootstrap-config-v1"

type DB struct {
	SQL           *sql.DB
	ReadOnly      bool
	LegacyCatalog bool
}

func Open(ctx context.Context, path string) (*DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o750); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}

	readOnly := false
	legacyCatalog := false
	if info, statErr := os.Stat(abs); statErr == nil && info.Size() > 0 {
		probe, probeErr := openSQL(abs, true)
		if probeErr != nil {
			return nil, fmt.Errorf("inspect existing sqlite database: %w", probeErr)
		}
		var hasTables, hasMarkerTable int
		probeErr = probe.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name NOT GLOB 'sqlite_*')`).Scan(&hasTables)
		if probeErr == nil {
			probeErr = probe.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='biligo_schema_migrations')`).Scan(&hasMarkerTable)
		}
		hasBiligoMarker := false
		if probeErr == nil && hasMarkerTable != 0 {
			probeErr = probe.QueryRowContext(ctx, `SELECT
				count(CASE WHEN version = ? THEN 1 END) = 1
				AND count(CASE WHEN version NOT IN (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) THEN 1 END) = 0,
				count(CASE WHEN version = ? THEN 1 END) = 1
				FROM biligo_schema_migrations`, bootstrapVersion, bootstrapVersion, taskQueueVersion, catalogVersion, watchLaterCatalogVersion, collectionCatalogVersion, submissionCatalogVersion, chapterCatalogVersion, chapterSeasonVersion, groupChaptersVersion, mediaMetadataVersion, playStreamCacheVersion, scanNotificationVersion, videoSeasonVersion, videoEpisodeNumberVersion, sourceSidecarsVersion, scanStrategyVersion, submissionSeasonsVersion, downloadProgressVersion, downloadAverageVersion, downloadSamplesVersion, heiOverlayVersion, heiOverlayVersion).Scan(&hasBiligoMarker, &legacyCatalog)
		}
		_ = probe.Close()
		if probeErr != nil {
			return nil, fmt.Errorf("inspect existing sqlite schema: %w", probeErr)
		}
		readOnly = hasTables != 0 && !hasBiligoMarker
	}

	sqlDB, err := openSQL(abs, readOnly)
	if err != nil {
		return nil, fmt.Errorf("open sqlite database: %w", err)
	}
	// Originals and unknown future versions stay read-only. The explicit
	// migration command adds the writable marker only to a validated copy.
	if !readOnly {
		if _, err := sqlDB.ExecContext(ctx, `PRAGMA journal_mode=WAL`); err != nil {
			_ = sqlDB.Close()
			return nil, fmt.Errorf("enable sqlite WAL: %w", err)
		}
	}
	// Start with one connection so per-connection PRAGMAs and SQLite writes have
	// predictable behavior. Increase only after measuring actual task workloads.
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	sqlDB.SetConnMaxLifetime(0)

	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(pingCtx); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("ping sqlite database: %w", err)
	}
	return &DB{SQL: sqlDB, ReadOnly: readOnly, LegacyCatalog: !readOnly && legacyCatalog}, nil
}

func openSQL(path string, readOnly bool) (*sql.DB, error) {
	fileURL := &url.URL{Scheme: "file", Path: path}
	query := url.Values{}
	query.Add("_pragma", "busy_timeout(5000)")
	query.Add("_pragma", "foreign_keys(ON)")
	if readOnly {
		query.Set("mode", "ro")
	}
	fileURL.RawQuery = query.Encode()
	return sql.Open("sqlite", fileURL.String())
}

// InitializeEmptyDatabase creates only the biligo bootstrap/config metadata for a
// genuinely empty SQLite file. Existing or legacy databases are left untouched.
func (db *DB) InitializeEmptyDatabase(ctx context.Context) (bool, error) {
	if db.ReadOnly {
		return false, nil
	}
	var tables int
	if err := db.SQL.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE name NOT GLOB 'sqlite_*'`).Scan(&tables); err != nil {
		return false, err
	}
	if tables != 0 {
		return false, nil
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	statements := []string{
		`CREATE TABLE config_items (key_name VARCHAR(100) PRIMARY KEY NOT NULL, value_json TEXT NOT NULL, updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE config_changes (id INTEGER PRIMARY KEY AUTOINCREMENT NOT NULL, key_name VARCHAR(100) NOT NULL, old_value TEXT, new_value TEXT NOT NULL, changed_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE INDEX idx_config_change_key_time ON config_changes (key_name, changed_at)`,
		`CREATE TABLE biligo_schema_migrations (version TEXT PRIMARY KEY NOT NULL, applied_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return false, fmt.Errorf("initialize new database: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO biligo_schema_migrations(version) VALUES (?)`, bootstrapVersion); err != nil {
		return false, fmt.Errorf("record bootstrap migration: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func (db *DB) Close() error { return db.SQL.Close() }

func (db *DB) AuthToken(ctx context.Context) (string, error) {
	var raw string
	err := db.SQL.QueryRowContext(ctx,
		`SELECT value_json FROM config_items WHERE key_name = ?`, "auth_token",
	).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var token string
	if err := json.Unmarshal([]byte(raw), &token); err != nil {
		return "", fmt.Errorf("decode auth_token config value: %w", err)
	}
	return token, nil
}

func (db *DB) SetInitialAuthToken(ctx context.Context, token string) (bool, error) {
	if db.ReadOnly {
		return false, errors.New("legacy database is read-only until biligo compatibility migrations are available")
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var raw string
	err = tx.QueryRowContext(ctx, `SELECT value_json FROM config_items WHERE key_name = ?`, "auth_token").Scan(&raw)
	if err == nil {
		var existing string
		if err := json.Unmarshal([]byte(raw), &existing); err != nil {
			return false, fmt.Errorf("decode existing auth_token config value: %w", err)
		}
		if existing != "" {
			return false, nil
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	encoded, err := json.Marshal(token)
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO config_items(key_name,value_json,updated_at) VALUES(?,?,CURRENT_TIMESTAMP) ON CONFLICT(key_name) DO UPDATE SET value_json=excluded.value_json,updated_at=CURRENT_TIMESTAMP`, "auth_token", string(encoded)); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO config_changes(key_name,old_value,new_value,changed_at) VALUES(?,?,?,CURRENT_TIMESTAMP)`, "auth_token", nullableString(raw), string(encoded)); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func (db *DB) HasTable(ctx context.Context, table string) (bool, error) {
	var count int
	err := db.SQL.QueryRowContext(ctx,
		`SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, table,
	).Scan(&count)
	return count > 0, err
}
