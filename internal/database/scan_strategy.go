package database

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

const (
	scanStrategyVersion   = "source-scan-strategy-v1"
	scanBatchKey          = "submission_scan_batch_size"
	adaptiveScanKey       = "submission_adaptive_scan"
	adaptiveMaxKey        = "submission_adaptive_max_hours"
	legacyScanStrategyKey = "submission_scan_strategy"
)

const scanStrategySchema = `CREATE TABLE biligo_source_scan_state (
	source_kind TEXT NOT NULL, source_id INTEGER NOT NULL, last_scan_ms INTEGER NOT NULL,
	no_update_streak INTEGER NOT NULL, task_id TEXT NOT NULL, PRIMARY KEY(source_kind,source_id)
)`

type ScanStrategy struct {
	BatchSize int  `json:"submission_scan_batch_size"`
	Adaptive  bool `json:"submission_adaptive_scan"`
	MaxHours  int  `json:"submission_adaptive_max_hours"`
}

func scanStrategySetting(key string) bool {
	return key == scanBatchKey || key == adaptiveScanKey || key == adaptiveMaxKey || key == legacyScanStrategyKey
}

func validateScanStrategySetting(key string, raw []byte) error {
	if key == legacyScanStrategyKey {
		var legacy map[string]json.RawMessage
		if json.Unmarshal(raw, &legacy) == nil && legacy != nil {
			for rawKey, managed := range map[string]string{"batch_size": scanBatchKey, "adaptive_enabled": adaptiveScanKey, "adaptive_max_hours": adaptiveMaxKey} {
				if field, exists := legacy[rawKey]; exists {
					if err := validateScanStrategySetting(managed, field); err != nil {
						return err
					}
				}
			}
			return nil
		}
		return fmt.Errorf("%w: %s", ErrSettingValue, key)
	}
	if key == adaptiveScanKey {
		var flag *bool
		if json.Unmarshal(raw, &flag) == nil && flag != nil {
			return nil
		}
	} else {
		var n *int
		if json.Unmarshal(raw, &n) == nil && n != nil && *n >= 0 && (key != adaptiveMaxKey || *n > 0 && *n <= 168) {
			return nil
		}
	}
	return fmt.Errorf("%w: %s", ErrSettingValue, key)
}

func (db *DB) ScanStrategy(ctx context.Context) (ScanStrategy, error) {
	return readScanStrategy(ctx, db.SQL)
}

func readScanStrategy(ctx context.Context, reader settingReader) (ScanStrategy, error) {
	var batch, adaptive, maximum sql.NullString
	var legacy string
	err := reader.QueryRowContext(ctx, `SELECT
		(SELECT value_json FROM config_items WHERE key_name=?),
		(SELECT value_json FROM config_items WHERE key_name=?),
		(SELECT value_json FROM config_items WHERE key_name=?),
		COALESCE((SELECT value_json FROM config_items WHERE key_name=?),'{}')`,
		scanBatchKey, adaptiveScanKey, adaptiveMaxKey, legacyScanStrategyKey).Scan(&batch, &adaptive, &maximum, &legacy)
	if err != nil {
		return ScanStrategy{}, err
	}
	result := ScanStrategy{MaxHours: 24}
	var old map[string]json.RawMessage
	if err := json.Unmarshal([]byte(legacy), &old); err != nil {
		return ScanStrategy{}, err
	}
	for _, item := range []struct {
		key, oldKey string
		current     sql.NullString
		field       any
	}{
		{scanBatchKey, "batch_size", batch, &result.BatchSize},
		{adaptiveScanKey, "adaptive_enabled", adaptive, &result.Adaptive},
		{adaptiveMaxKey, "adaptive_max_hours", maximum, &result.MaxHours},
	} {
		raw := old[item.oldKey]
		if item.current.Valid {
			raw = []byte(item.current.String)
		}
		if raw == nil {
			continue
		}
		if err := validateScanStrategySetting(item.key, raw); err != nil {
			return ScanStrategy{}, err
		}
		if err := json.Unmarshal(raw, item.field); err != nil {
			return ScanStrategy{}, err
		}
	}
	return result, nil
}

func (k ScanSourceKind) usesScanStrategy() bool {
	return k == FavoriteKind || k == CollectionKind || k == SubmissionKind
}

func recordScanCompletion(ctx context.Context, tx *sql.Tx, kind ScanSourceKind, id int32, job Task) error {
	strategy, err := readScanStrategy(ctx, tx)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO biligo_source_scan_state(source_kind, source_id, last_scan_ms, no_update_streak, task_id)
		SELECT ?,?, ?,CASE WHEN ? AND COALESCE(json_extract(task_data,'$.discovered_video'),0)=0 THEN 1 ELSE 0 END,public_id
		FROM task_queue WHERE public_id=?
		ON CONFLICT(source_kind,source_id) DO UPDATE SET last_scan_ms=excluded.last_scan_ms,task_id=excluded.task_id,
			no_update_streak=CASE WHEN excluded.no_update_streak=0 THEN 0 ELSE min(no_update_streak+1,4) END
		WHERE biligo_source_scan_state.task_id<>excluded.task_id`, kind, id, time.Now().UnixMilli(), strategy.Adaptive, job.ID)
	return err
}

type scheduledSource struct {
	kind     ScanSourceKind
	id       int32
	lastScan int64
}

func (db *DB) strategySources(ctx context.Context, tx *sql.Tx, now time.Time, interval time.Duration, strategy ScanStrategy) ([]scheduledSource, error) {
	var result []scheduledSource
	for _, kind := range []ScanSourceKind{FavoriteKind, CollectionKind, SubmissionKind} {
		legacyFields := "NULL,NULL"
		if kind == SubmissionKind {
			legacyFields = "s.last_scan_at,s.next_scan_at"
		}
		taskType := scanSourceSpec(kind, 0).Type
		rows, err := tx.QueryContext(ctx, `SELECT s.id,state.last_scan_ms,COALESCE(state.no_update_streak,0),`+legacyFields+`,
			(SELECT max(CAST(strftime('%s',t.created_at) AS INTEGER)) FROM task_queue t
				WHERE t.task_type=? AND t.dedupe_key=CAST(s.id AS TEXT) AND t.status='failed')
			FROM `+kind.table()+` s LEFT JOIN biligo_source_scan_state state ON state.source_kind=? AND state.source_id=s.id
			WHERE s.enabled=1 AND NOT EXISTS (SELECT 1 FROM task_queue t
				WHERE t.task_type=? AND t.dedupe_key=CAST(s.id AS TEXT) AND t.status IN ('pending','processing'))`,
			taskType, kind, taskType)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			source := scheduledSource{kind: kind}
			var last, failedAt sql.NullInt64
			var oldLast, oldDue sql.NullString
			var streak int
			if err := rows.Scan(&source.id, &last, &streak, &oldLast, &oldDue, &failedAt); err != nil {
				rows.Close()
				return nil, err
			}
			source.lastScan = last.Int64
			var due time.Time
			if last.Valid {
				due = time.UnixMilli(source.lastScan).Add(adaptiveScanDelay(interval, streak, strategy.MaxHours))
			} else {
				source.lastScan = catalogTimestamp(oldLast.String, db.LegacyCatalog) * 1000
				due = time.Unix(catalogTimestamp(oldDue.String, db.LegacyCatalog), 0)
			}
			if !strategy.Adaptive || !now.Before(due) {
				source.lastScan = max(source.lastScan, failedAt.Int64*1000)
				result = append(result, source)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	slices.SortStableFunc(result, func(a, b scheduledSource) int {
		if order := cmp.Compare(a.lastScan, b.lastScan); order != 0 {
			return order
		}
		if order := cmp.Compare(a.id, b.id); order != 0 {
			return order
		}
		return cmp.Compare(a.kind, b.kind)
	})
	if strategy.BatchSize > 0 && len(result) > strategy.BatchSize {
		result = result[:strategy.BatchSize]
	}
	return result, nil
}

func adaptiveScanDelay(base time.Duration, streak, maxHours int) time.Duration {
	multipliers := [...]time.Duration{1, 3, 9, 36, 72}
	multiplier := multipliers[min(max(streak, 0), len(multipliers)-1)]
	cap := time.Duration(maxHours) * time.Hour
	if base > cap/multiplier {
		return max(base, cap)
	}
	return base * multiplier
}
