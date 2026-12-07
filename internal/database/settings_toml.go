package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
)

// ImportHEITOML imports a local file independently of the legacy SQLite
// configuration marker. A preview opens the destination SQLite file read-only.
func ImportHEITOML(ctx context.Context, databasePath, source string, dryRun bool) (ConfigImportReport, error) {
	report := newConfigImportReport(dryRun)
	legacy, err := readHEITOML(source)
	if err != nil {
		return report, err
	}
	info, err := os.Stat(databasePath)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return report, errors.New("需要指定已初始化的 SQLite 数据库")
	}
	path, err := filepath.Abs(databasePath)
	if err != nil {
		return report, err
	}
	var db *DB
	if dryRun {
		conn, err := openSQL(path, true)
		if err != nil {
			return report, err
		}
		db = &DB{SQL: conn, ReadOnly: true}
	} else {
		db, err = Open(ctx, path)
		if err != nil {
			return report, err
		}
	}
	defer db.Close()
	if !dryRun && db.ReadOnly {
		return report, ErrCatalogReadOnly
	}
	tx, err := db.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: dryRun})
	if err != nil {
		return report, err
	}
	defer tx.Rollback()
	var hasItems bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='config_items')").Scan(&hasItems); err != nil {
		return report, err
	}
	_, stamp := db.configImportTime()
	if err := importLegacySettings(ctx, tx, &report, legacy, hasItems, stamp); err != nil {
		return report, err
	}
	if dryRun {
		return report, nil
	}
	if err := tx.Commit(); err != nil {
		return report, err
	}
	report.Applied = len(report.MappedKeys) > 0
	return report, nil
}

func readHEITOML(path string) (map[string]json.RawMessage, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("需要指定本地 TOML 配置文件")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("无法打开 TOML 配置文件")
	}
	defer file.Close()
	const maxConfigSize = 1 << 20
	body, err := io.ReadAll(io.LimitReader(file, maxConfigSize+1))
	if err != nil || len(body) > maxConfigSize {
		return nil, errors.New("无法读取 TOML 配置文件或文件超过 1 MiB")
	}
	var values map[string]any
	if toml.Unmarshal(body, &values) != nil {
		return nil, errors.New("TOML 配置格式无效")
	}
	settings := make(map[string]json.RawMessage, len(values))
	for key, value := range values {
		raw, _ := json.Marshal(value)
		settings[key] = raw
	}
	return settings, nil
}
