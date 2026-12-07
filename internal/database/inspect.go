package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

//go:embed migrations/hei_develop_versions.txt
var legacyHistory string

type DatabaseReport struct {
	Kind                 string              `json:"kind"`
	SQLiteVersion        string              `json:"sqlite_version"`
	JournalMode          string              `json:"journal_mode"`
	PageCount            int64               `json:"page_count"`
	PageSize             int64               `json:"page_size"`
	SchemaSHA256         string              `json:"schema_sha256"`
	IntegrityOK          bool                `json:"integrity_ok"`
	ForeignKeyViolations int64               `json:"foreign_key_violations"`
	OrphanPages          int64               `json:"orphan_pages"`
	InvalidConfigValues  int64               `json:"invalid_config_values"`
	LegacyHistory        string              `json:"legacy_history,omitempty"`
	LegacyVersion        string              `json:"legacy_version,omitempty"`
	LegacyMigrationCount int                 `json:"legacy_migration_count,omitempty"`
	BiligoMigrations     []string            `json:"biligo_migrations,omitempty"`
	MissingColumns       map[string][]string `json:"missing_columns,omitempty"`
	Counts               map[string]int64    `json:"counts"`
	TaskStates           map[string]int64    `json:"task_states,omitempty"`
}

func existingDatabase(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("database path is required")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return "", errors.New("database must be a nonempty regular file")
	}
	return abs, nil
}

func InspectDatabase(ctx context.Context, path string) (DatabaseReport, error) {
	path, err := existingDatabase(path)
	if err != nil {
		return DatabaseReport{}, err
	}
	db, err := openSQL(path, true)
	if err != nil {
		return DatabaseReport{}, err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return DatabaseReport{}, err
	}
	defer tx.Rollback()

	report, err := inspect(ctx, tx)
	if err != nil {
		return report, err
	}
	return report, tx.Commit()
}

func inspect(ctx context.Context, tx *sql.Tx) (DatabaseReport, error) {
	r := DatabaseReport{Kind: "unknown", Counts: map[string]int64{}, MissingColumns: map[string][]string{}}
	for _, q := range []struct {
		sql    string
		target any
	}{
		{"SELECT sqlite_version()", &r.SQLiteVersion}, {"PRAGMA journal_mode", &r.JournalMode},
		{"PRAGMA page_count", &r.PageCount}, {"PRAGMA page_size", &r.PageSize},
	} {
		if err := tx.QueryRowContext(ctx, q.sql).Scan(q.target); err != nil {
			return r, err
		}
	}
	integrity, err := stringRows(ctx, tx, "PRAGMA integrity_check")
	if err != nil {
		return r, err
	}
	r.IntegrityOK = len(integrity) == 1 && integrity[0] == "ok"
	if !r.IntegrityOK {
		// Integrity output may contain raw database identifiers. Return only
		// stable summary fields, keeping reports safe to share for diagnosis.
		return r, nil
	}
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM pragma_foreign_key_check").Scan(&r.ForeignKeyViolations); err != nil {
		return r, err
	}

	hash, tables, err := readSchema(ctx, tx)
	if err != nil {
		return r, err
	}
	r.SchemaSHA256 = hash
	if tables["seaql_migrations"] {
		r.Kind = "hei"
		applied, err := stringRows(ctx, tx, "SELECT version FROM seaql_migrations ORDER BY version")
		if err != nil {
			return r, err
		}
		r.LegacyHistory, r.LegacyVersion = classifyLegacyHistory(applied)
		r.LegacyMigrationCount = len(applied)
	}
	if tables["biligo_schema_migrations"] {
		r.Kind = "biligo"
		r.BiligoMigrations, err = stringRows(ctx, tx, "SELECT version FROM biligo_schema_migrations ORDER BY version")
		if err != nil {
			return r, err
		}
	}
	if len(tables) == 0 {
		r.Kind = "empty"
	}
	// Identifiers are constant names used by the Go catalog and legacy API.
	requirements := map[string][]string{
		"favorite":       {"id", "f_id", "name", "enabled", "path", "filter_option", "latest_row_at", "download_charge_videos"},
		"collection":     {"id", "s_id", "m_id", "type", "aggregate_enabled", "filter_option"},
		"submission":     {"id", "upper_id", "upper_name", "use_dynamic_api", "filter_option"},
		"watch_later":    {"id", "path", "filter_option"},
		"video_source":   {"id", "type", "season_id", "media_id", "filter_option"},
		"video":          {"id", "bvid", "name", "path", "favtime", "download_status", "favorite_id", "total_file_size_bytes", "skip_reason"},
		"page":           {"id", "video_id", "pid", "cid", "path", "download_status", "danmaku_sync_generation"},
		"config_items":   {"key_name", "value_json", "updated_at"},
		"config_changes": {"id", "key_name", "new_value", "changed_at"},
		"task_queue":     {"id", "task_type", "task_data", "status", "retry_count", "created_at", "updated_at"},
	}
	if tables["seaql_migrations"] {
		requirements["video"] = append(requirements["video"], "upper_id", "upper_face", "intro", "ctime", "auto_download")
		requirements["page"] = append(requirements["page"], "duration", "width")
	}
	for table, required := range requirements {
		if !tables[table] {
			r.MissingColumns[table] = required
			continue
		}
		names, err := stringRows(ctx, tx, "SELECT name FROM pragma_table_info(?)", table)
		if err != nil {
			return r, err
		}
		present := make(map[string]bool, len(names))
		for _, name := range names {
			present[name] = true
		}
		for _, name := range required {
			if !present[name] {
				r.MissingColumns[table] = append(r.MissingColumns[table], name)
			}
		}
	}
	for table := range tables {
		if table == "biligo_schema_migrations" {
			continue
		}
		var count int64
		identifier := `"` + strings.ReplaceAll(table, `"`, `""`) + `"`
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+identifier).Scan(&count); err != nil {
			return r, err
		}
		r.Counts[table] = count
	}
	if tables["task_queue"] && len(r.MissingColumns["task_queue"]) == 0 {
		r.TaskStates, err = readTaskStates(ctx, tx)
		if err != nil {
			return r, err
		}
	}
	if tables["config_items"] && len(r.MissingColumns["config_items"]) == 0 {
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM config_items WHERE NOT json_valid(value_json)").Scan(&r.InvalidConfigValues); err != nil {
			return r, err
		}
	}
	if tables["video"] && tables["page"] && len(r.MissingColumns["video"]) == 0 && len(r.MissingColumns["page"]) == 0 {
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM page WHERE NOT EXISTS(
			SELECT 1 FROM video WHERE video.id=page.video_id)`).Scan(&r.OrphanPages); err != nil {
			return r, err
		}
	}
	return r, nil
}

func readSchema(ctx context.Context, tx *sql.Tx) (string, map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT type,name,tbl_name,COALESCE(sql,'') FROM sqlite_schema
		WHERE name NOT GLOB 'sqlite_*' ORDER BY type,name`)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	tables := map[string]bool{}
	for rows.Next() {
		var record [4]string
		if err := rows.Scan(&record[0], &record[1], &record[2], &record[3]); err != nil {
			return "", nil, err
		}
		if record[0] == "table" {
			tables[record[1]] = true
		}
		if err := encoder.Encode(record); err != nil {
			return "", nil, err
		}
	}
	return hex.EncodeToString(hash.Sum(nil)), tables, rows.Err()
}

func readTaskStates(ctx context.Context, tx *sql.Tx) (map[string]int64, error) {
	rows, err := tx.QueryContext(ctx, "SELECT status,count(*) FROM task_queue GROUP BY status")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	states := map[string]int64{}
	for rows.Next() {
		var state string
		var count int64
		if err := rows.Scan(&state, &count); err != nil {
			return nil, err
		}
		switch state {
		case TaskPending, TaskProcessing, TaskCompleted, TaskFailed, TaskCancelled:
		default:
			state = "unknown"
		}
		states[state] += count
	}
	return states, rows.Err()
}

func stringRows(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, rows.Err()
}

func classifyLegacyHistory(applied []string) (state, last string) {
	expected := strings.Fields(legacyHistory)
	if len(applied) == 0 {
		return "empty", ""
	}
	if len(applied) > len(expected) {
		return "unrecognized", ""
	}
	set := make(map[string]bool, len(applied))
	for _, version := range applied {
		set[version] = true
	}
	for _, version := range expected[:len(applied)] {
		if !set[version] {
			return "unrecognized", ""
		}
	}
	if len(applied) == len(expected) {
		return "known_head", expected[len(applied)-1]
	}
	return "known_prefix", expected[len(applied)-1]
}

var ErrSnapshotIntegrity = errors.New("database snapshot did not pass SQLite integrity_check")

func reportKnownSchema(report DatabaseReport) error {
	if !report.IntegrityOK {
		return ErrSnapshotIntegrity
	}
	if report.ForeignKeyViolations != 0 {
		return fmt.Errorf("database has %d foreign key violations", report.ForeignKeyViolations)
	}
	if report.OrphanPages != 0 || report.InvalidConfigValues != 0 {
		return fmt.Errorf("database has %d orphan pages and %d invalid JSON configuration values", report.OrphanPages, report.InvalidConfigValues)
	}
	return nil
}
