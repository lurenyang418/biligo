package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
)

const schemaV2Version = "schema-v2"

// sourceMeta stores kind-specific attributes in source.meta_json.
type sourceMeta struct {
	// favorite
	FID *int64 `json:"f_id,omitempty"`
	// collection
	SID            *int64  `json:"s_id,omitempty"`
	MID            *int64  `json:"m_id,omitempty"`
	CollectionType *int32  `json:"collection_type,omitempty"`
	Cover          *string `json:"cover,omitempty"`
	// submission
	UpperID        *int64   `json:"upper_id,omitempty"`
	SelectedVideos []string `json:"selected_videos,omitempty"`
	UseDynamicAPI  *bool    `json:"use_dynamic_api,omitempty"`
	// bangumi / pugv
	SeasonID           *string  `json:"season_id,omitempty"`
	MediaID            *string  `json:"media_id,omitempty"`
	EpisodeID          *string  `json:"ep_id,omitempty"`
	DownloadAllSeasons *bool    `json:"download_all_seasons,omitempty"`
	SelectedSeasons    []string `json:"selected_seasons,omitempty"`
}

func encodeSourceMeta(m sourceMeta) string {
	raw, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

func decodeSourceMeta(raw []byte) sourceMeta {
	var m sourceMeta
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &m)
	}
	return m
}

func sourceExternalKey(kind ScanSourceKind, m sourceMeta) string {
	switch kind {
	case FavoriteKind:
		if m.FID != nil {
			return strconv.FormatInt(*m.FID, 10)
		}
	case CollectionKind:
		var mid, sid int64
		var ctype int32
		if m.MID != nil {
			mid = *m.MID
		}
		if m.SID != nil {
			sid = *m.SID
		}
		if m.CollectionType != nil {
			ctype = *m.CollectionType
		}
		return fmt.Sprintf("%d:%d:%d", mid, sid, ctype)
	case SubmissionKind:
		if m.UpperID != nil {
			return strconv.FormatInt(*m.UpperID, 10)
		}
	case WatchLaterKind:
		return "default"
	case BangumiKind, PugvKind:
		if m.SeasonID != nil {
			return *m.SeasonID
		}
	}
	return ""
}

// migrateV1ToV2 upgrades an existing biligo v1 (5-source-table) database to the
// unified v2 schema losslessly. It creates a .v1.bak backup first if on disk.
func (db *DB) migrateV1ToV2(ctx context.Context) error {
	// Create a safety backup of the v1 database before rebuilding tables.
	if dbPath, err := db.mainDatabasePath(ctx); err == nil && dbPath != "" {
		backupPath := dbPath + ".v1.bak"
		if _, statErr := os.Stat(backupPath); os.IsNotExist(statErr) {
			if _, err := db.SQL.ExecContext(ctx, "VACUUM INTO ?", backupPath); err != nil {
				return fmt.Errorf("backup v1 database to %s before v2 migration: %w", backupPath, err)
			}
		}
	}

	if _, err := db.SQL.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
		return fmt.Errorf("disable foreign keys for v2 migration: %w", err)
	}
	defer func() {
		_, _ = db.SQL.ExecContext(ctx, "PRAGMA foreign_keys = ON")
	}()

	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// 1. Create the new unified source table.
	if _, err := tx.ExecContext(ctx, `CREATE TABLE source (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		kind TEXT NOT NULL CHECK(kind IN ('favorite','collection','submission','watch_later','bangumi','pugv')),
		external_key TEXT NOT NULL,
		name TEXT NOT NULL DEFAULT '',
		path TEXT NOT NULL DEFAULT '',
		enabled BOOLEAN NOT NULL DEFAULT 1,
		created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
		latest_row_at TEXT NOT NULL DEFAULT '',
		scan_deleted_videos BOOLEAN NOT NULL DEFAULT 0,
		scan_deleted_videos_once BOOLEAN NOT NULL DEFAULT 0,
		filter_option TEXT,
		blacklist_keywords TEXT,
		whitelist_keywords TEXT,
		keyword_case_sensitive BOOLEAN NOT NULL DEFAULT 0,
		min_duration_seconds INTEGER,
		max_duration_seconds INTEGER,
		published_after TEXT,
		published_before TEXT,
		audio_only BOOLEAN NOT NULL DEFAULT 0,
		audio_only_m4a_only BOOLEAN NOT NULL DEFAULT 0,
		flat_folder BOOLEAN NOT NULL DEFAULT 0,
		download_charge_videos BOOLEAN NOT NULL DEFAULT 0,
		download_cover BOOLEAN NOT NULL DEFAULT 1,
		download_nfo BOOLEAN NOT NULL DEFAULT 1,
		download_danmaku BOOLEAN NOT NULL DEFAULT 0,
		download_subtitle BOOLEAN NOT NULL DEFAULT 0,
		download_ai_subtitle BOOLEAN NOT NULL DEFAULT 0,
		ai_subtitle_language TEXT NOT NULL DEFAULT 'zh-CN',
		last_scan_ms INTEGER NOT NULL DEFAULT 0,
		no_update_streak INTEGER NOT NULL DEFAULT 0,
		last_scan_task_id TEXT NOT NULL DEFAULT '',
		meta_json TEXT NOT NULL DEFAULT '{}',
		UNIQUE(kind, external_key)
	)`); err != nil {
		return fmt.Errorf("create source table: %w", err)
	}

	// Read scan state from biligo_source_scan_state if present.
	type scanState struct {
		lastScanMS     int64
		noUpdateStreak int64
		taskID         string
	}
	scanStates := map[string]scanState{}
	hasScanState, err := txTableExists(ctx, tx, "biligo_source_scan_state")
	if err != nil {
		return err
	}
	if hasScanState {
		rows, err := tx.QueryContext(ctx, `SELECT source_kind, source_id, last_scan_ms, no_update_streak, task_id FROM biligo_source_scan_state`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var kind string
			var id int32
			var st scanState
			if err := rows.Scan(&kind, &id, &st.lastScanMS, &st.noUpdateStreak, &st.taskID); err != nil {
				rows.Close()
				return err
			}
			scanStates[fmt.Sprintf("%s:%d", kind, id)] = st
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}

	// Map (oldKind, oldID) -> new source.id.
	type oldSourceKey struct {
		kind ScanSourceKind
		id   int32
	}
	idMap := map[oldSourceKey]int32{}
	seenExtKey := map[string]bool{}

	hasCoverCol, err := tableColumnExists(ctx, tx, "favorite", "download_cover")
	if err != nil {
		return err
	}
	sidecarSelect := "1, 1"
	if hasCoverCol {
		sidecarSelect = "COALESCE(download_cover,1), COALESCE(download_nfo,1)"
	}

	insertSource := func(kind ScanSourceKind, oldID int32, name, path string, enabled bool,
		createdAt, latestRowAt string, scanDeleted, scanDeletedOnce bool,
		filterOpt, black, white, legacyKW, legacyMode sql.NullString, caseSensitive bool,
		minDur, maxDur sql.NullInt64, pubAfter, pubBefore sql.NullString,
		audioOnly, m4aOnly, flat, charge, cover, nfo, danmaku, subtitle, aiSub bool, aiLang string,
		meta sourceMeta, fallbackStreak int64) error {
		// Migrate legacy keyword_filters / keyword_filter_mode if blacklist & whitelist are both NULL.
		if !black.Valid && !white.Valid && legacyKW.Valid && strings.TrimSpace(legacyKW.String) != "" {
			caseSensitive = true
			if legacyMode.Valid && legacyMode.String == "whitelist" {
				white = legacyKW
				black = sql.NullString{String: "[]", Valid: true}
			} else {
				black = legacyKW
				white = sql.NullString{String: "[]", Valid: true}
			}
		}
		if strings.TrimSpace(aiLang) == "" {
			aiLang = "zh-CN"
		}
		st := scanStates[fmt.Sprintf("%s:%d", kind, oldID)]
		if st.noUpdateStreak == 0 && fallbackStreak > 0 {
			st.noUpdateStreak = fallbackStreak
		}
		extKey := sourceExternalKey(kind, meta)
		if extKey == "" || seenExtKey[string(kind)+"\x00"+extKey] {
			extKey = fmt.Sprintf("legacy-%d", oldID)
		}
		seenExtKey[string(kind)+"\x00"+extKey] = true
		var newID int32
		err := tx.QueryRowContext(ctx, `INSERT INTO source(
			kind, external_key, name, path, enabled, created_at, latest_row_at,
			scan_deleted_videos, scan_deleted_videos_once, filter_option,
			blacklist_keywords, whitelist_keywords, keyword_case_sensitive,
			min_duration_seconds, max_duration_seconds, published_after, published_before,
			audio_only, audio_only_m4a_only, flat_folder, download_charge_videos,
			download_cover, download_nfo, download_danmaku, download_subtitle,
			download_ai_subtitle, ai_subtitle_language,
			last_scan_ms, no_update_streak, last_scan_task_id, meta_json
		) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) RETURNING id`,
			string(kind), extKey, name, path, enabled, createdAt, latestRowAt,
			scanDeleted, scanDeletedOnce, filterOpt,
			black, white, caseSensitive,
			minDur, maxDur, pubAfter, pubBefore,
			audioOnly, m4aOnly, flat, charge,
			cover, nfo, danmaku, subtitle,
			aiSub, aiLang,
			st.lastScanMS, st.noUpdateStreak, st.taskID, encodeSourceMeta(meta),
		).Scan(&newID)
		if err != nil {
			return fmt.Errorf("migrate %s #%d: %w", kind, oldID, err)
		}
		idMap[oldSourceKey{kind: kind, id: oldID}] = newID
		return nil
	}

	commonCols := `id, path, enabled, CAST(created_at AS TEXT), CAST(latest_row_at AS TEXT),
		scan_deleted_videos, scan_deleted_videos_once, filter_option,
		blacklist_keywords, whitelist_keywords, keyword_filters, keyword_filter_mode, keyword_case_sensitive,
		min_duration_seconds, max_duration_seconds, published_after, published_before,
		audio_only, audio_only_m4a_only, flat_folder, download_charge_videos, ` + sidecarSelect + `,
		download_danmaku, download_subtitle, download_ai_subtitle, ai_subtitle_language`

	// Migrate favorite
	if ok, err := txTableExists(ctx, tx, "favorite"); err != nil {
		return err
	} else if ok {
		rows, err := tx.QueryContext(ctx, `SELECT `+commonCols+`, name, f_id FROM favorite ORDER BY id`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var oldID int32
			var path, createdAt, latestRowAt, aiLang, name string
			var enabled, scanDel, scanDelOnce, caseSens, audioOnly, m4aOnly, flat, charge, cover, nfo, danmaku, subtitle, aiSub bool
			var filterOpt, black, white, legacyKW, legacyMode, pubAfter, pubBefore sql.NullString
			var minDur, maxDur sql.NullInt64
			var fid int64
			if err := rows.Scan(&oldID, &path, &enabled, &createdAt, &latestRowAt,
				&scanDel, &scanDelOnce, &filterOpt,
				&black, &white, &legacyKW, &legacyMode, &caseSens,
				&minDur, &maxDur, &pubAfter, &pubBefore,
				&audioOnly, &m4aOnly, &flat, &charge, &cover, &nfo,
				&danmaku, &subtitle, &aiSub, &aiLang, &name, &fid); err != nil {
				rows.Close()
				return err
			}
			f := fid
			if err := insertSource(FavoriteKind, oldID, name, path, enabled, createdAt, latestRowAt,
				scanDel, scanDelOnce, filterOpt, black, white, legacyKW, legacyMode, caseSens,
				minDur, maxDur, pubAfter, pubBefore, audioOnly, m4aOnly, flat, charge, cover, nfo,
				danmaku, subtitle, aiSub, aiLang, sourceMeta{FID: &f}, 0); err != nil {
				rows.Close()
				return err
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}

	// Migrate collection
	if ok, err := txTableExists(ctx, tx, "collection"); err != nil {
		return err
	} else if ok {
		rows, err := tx.QueryContext(ctx, `SELECT `+commonCols+`, name, s_id, m_id, type, cover FROM collection ORDER BY id`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var oldID int32
			var path, createdAt, latestRowAt, aiLang, name string
			var enabled, scanDel, scanDelOnce, caseSens, audioOnly, m4aOnly, flat, charge, coverFlag, nfo, danmaku, subtitle, aiSub bool
			var filterOpt, black, white, legacyKW, legacyMode, pubAfter, pubBefore, coverURL sql.NullString
			var minDur, maxDur sql.NullInt64
			var sid, mid int64
			var ctype int32
			if err := rows.Scan(&oldID, &path, &enabled, &createdAt, &latestRowAt,
				&scanDel, &scanDelOnce, &filterOpt,
				&black, &white, &legacyKW, &legacyMode, &caseSens,
				&minDur, &maxDur, &pubAfter, &pubBefore,
				&audioOnly, &m4aOnly, &flat, &charge, &coverFlag, &nfo,
				&danmaku, &subtitle, &aiSub, &aiLang, &name, &sid, &mid, &ctype, &coverURL); err != nil {
				rows.Close()
				return err
			}
			s, m, ct := sid, mid, ctype
			meta := sourceMeta{SID: &s, MID: &m, CollectionType: &ct}
			if coverURL.Valid && coverURL.String != "" {
				c := coverURL.String
				meta.Cover = &c
			}
			if err := insertSource(CollectionKind, oldID, name, path, enabled, createdAt, latestRowAt,
				scanDel, scanDelOnce, filterOpt, black, white, legacyKW, legacyMode, caseSens,
				minDur, maxDur, pubAfter, pubBefore, audioOnly, m4aOnly, flat, charge, coverFlag, nfo,
				danmaku, subtitle, aiSub, aiLang, meta, 0); err != nil {
				rows.Close()
				return err
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}

	// Migrate submission
	if ok, err := txTableExists(ctx, tx, "submission"); err != nil {
		return err
	} else if ok {
		rows, err := tx.QueryContext(ctx, `SELECT `+commonCols+`, upper_name, upper_id, selected_videos, use_dynamic_api, no_update_streak FROM submission ORDER BY id`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var oldID int32
			var path, createdAt, latestRowAt, aiLang, name string
			var enabled, scanDel, scanDelOnce, caseSens, audioOnly, m4aOnly, flat, charge, cover, nfo, danmaku, subtitle, aiSub, useDyn bool
			var filterOpt, black, white, legacyKW, legacyMode, pubAfter, pubBefore, selectedRaw sql.NullString
			var minDur, maxDur sql.NullInt64
			var upperID, streak int64
			if err := rows.Scan(&oldID, &path, &enabled, &createdAt, &latestRowAt,
				&scanDel, &scanDelOnce, &filterOpt,
				&black, &white, &legacyKW, &legacyMode, &caseSens,
				&minDur, &maxDur, &pubAfter, &pubBefore,
				&audioOnly, &m4aOnly, &flat, &charge, &cover, &nfo,
				&danmaku, &subtitle, &aiSub, &aiLang, &name, &upperID, &selectedRaw, &useDyn, &streak); err != nil {
				rows.Close()
				return err
			}
			u, d := upperID, useDyn
			meta := sourceMeta{UpperID: &u, UseDynamicAPI: &d}
			if selectedRaw.Valid && strings.TrimSpace(selectedRaw.String) != "" {
				var sel []string
				if json.Unmarshal([]byte(selectedRaw.String), &sel) == nil {
					meta.SelectedVideos = sel
				}
			}
			if err := insertSource(SubmissionKind, oldID, name, path, enabled, createdAt, latestRowAt,
				scanDel, scanDelOnce, filterOpt, black, white, legacyKW, legacyMode, caseSens,
				minDur, maxDur, pubAfter, pubBefore, audioOnly, m4aOnly, flat, charge, cover, nfo,
				danmaku, subtitle, aiSub, aiLang, meta, streak); err != nil {
				rows.Close()
				return err
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}

	// Migrate watch_later
	if ok, err := txTableExists(ctx, tx, "watch_later"); err != nil {
		return err
	} else if ok {
		rows, err := tx.QueryContext(ctx, `SELECT `+commonCols+` FROM watch_later ORDER BY id`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var oldID int32
			var path, createdAt, latestRowAt, aiLang string
			var enabled, scanDel, scanDelOnce, caseSens, audioOnly, m4aOnly, flat, charge, cover, nfo, danmaku, subtitle, aiSub bool
			var filterOpt, black, white, legacyKW, legacyMode, pubAfter, pubBefore sql.NullString
			var minDur, maxDur sql.NullInt64
			if err := rows.Scan(&oldID, &path, &enabled, &createdAt, &latestRowAt,
				&scanDel, &scanDelOnce, &filterOpt,
				&black, &white, &legacyKW, &legacyMode, &caseSens,
				&minDur, &maxDur, &pubAfter, &pubBefore,
				&audioOnly, &m4aOnly, &flat, &charge, &cover, &nfo,
				&danmaku, &subtitle, &aiSub, &aiLang); err != nil {
				rows.Close()
				return err
			}
			if err := insertSource(WatchLaterKind, oldID, "稍后再看", path, enabled, createdAt, latestRowAt,
				scanDel, scanDelOnce, filterOpt, black, white, legacyKW, legacyMode, caseSens,
				minDur, maxDur, pubAfter, pubBefore, audioOnly, m4aOnly, flat, charge, cover, nfo,
				danmaku, subtitle, aiSub, aiLang, sourceMeta{}, 0); err != nil {
				rows.Close()
				return err
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}

	// Migrate video_source (bangumi type=1, pugv type=2)
	if ok, err := txTableExists(ctx, tx, "video_source"); err != nil {
		return err
	} else if ok {
		rows, err := tx.QueryContext(ctx, `SELECT `+commonCols+`, name, type, season_id, media_id, ep_id, download_all_seasons, selected_seasons FROM video_source ORDER BY id`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var oldID int32
			var path, createdAt, latestRowAt, aiLang, name string
			var enabled, scanDel, scanDelOnce, caseSens, audioOnly, m4aOnly, flat, charge, cover, nfo, danmaku, subtitle, aiSub bool
			var filterOpt, black, white, legacyKW, legacyMode, pubAfter, pubBefore, seasonID, mediaID, epID, selSeasons sql.NullString
			var minDur, maxDur sql.NullInt64
			var downloadAll sql.NullBool
			var epType int
			if err := rows.Scan(&oldID, &path, &enabled, &createdAt, &latestRowAt,
				&scanDel, &scanDelOnce, &filterOpt,
				&black, &white, &legacyKW, &legacyMode, &caseSens,
				&minDur, &maxDur, &pubAfter, &pubBefore,
				&audioOnly, &m4aOnly, &flat, &charge, &cover, &nfo,
				&danmaku, &subtitle, &aiSub, &aiLang, &name, &epType,
				&seasonID, &mediaID, &epID, &downloadAll, &selSeasons); err != nil {
				rows.Close()
				return err
			}
			kind := BangumiKind
			if epType == 2 {
				kind = PugvKind
			}
			var meta sourceMeta
			if seasonID.Valid {
				s := seasonID.String
				meta.SeasonID = &s
			}
			if mediaID.Valid {
				m := mediaID.String
				meta.MediaID = &m
			}
			if epID.Valid {
				e := epID.String
				meta.EpisodeID = &e
			}
			if downloadAll.Valid {
				a := downloadAll.Bool
				meta.DownloadAllSeasons = &a
			}
			if selSeasons.Valid && strings.TrimSpace(selSeasons.String) != "" {
				var ids []string
				if json.Unmarshal([]byte(selSeasons.String), &ids) == nil {
					meta.SelectedSeasons = ids
				}
			}
			if err := insertSource(kind, oldID, name, path, enabled, createdAt, latestRowAt,
				scanDel, scanDelOnce, filterOpt, black, white, legacyKW, legacyMode, caseSens,
				minDur, maxDur, pubAfter, pubBefore, audioOnly, m4aOnly, flat, charge, cover, nfo,
				danmaku, subtitle, aiSub, aiLang, meta, 0); err != nil {
				rows.Close()
				return err
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}

	// 2. Rebuild video table with unified source_id.
	if _, err := tx.ExecContext(ctx, `CREATE TABLE video_v2 (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		source_id INTEGER REFERENCES source(id) ON DELETE CASCADE,
		bvid TEXT NOT NULL,
		ep_id TEXT NOT NULL DEFAULT '',
		name TEXT NOT NULL,
		upper_name TEXT NOT NULL DEFAULT '',
		path TEXT NOT NULL DEFAULT '',
		category INTEGER NOT NULL DEFAULT 0,
		intro TEXT NOT NULL DEFAULT '',
		download_status INTEGER NOT NULL DEFAULT 0,
		cover TEXT NOT NULL DEFAULT '',
		valid BOOLEAN NOT NULL DEFAULT 1,
		is_charge_video BOOLEAN NOT NULL DEFAULT 0,
		deleted INTEGER NOT NULL DEFAULT 0,
		pubtime TEXT NOT NULL DEFAULT '',
		favtime INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
		total_file_size_bytes INTEGER,
		skip_reason TEXT,
		season_id TEXT,
		season_number INTEGER,
		episode_number INTEGER
	)`); err != nil {
		return fmt.Errorf("create video_v2: %w", err)
	}

	hasIntro, _ := tableColumnExists(ctx, tx, "video", "intro")
	hasSeasonID, _ := tableColumnExists(ctx, tx, "video", "season_id")
	hasEpisodeNum, _ := tableColumnExists(ctx, tx, "video", "episode_number")
	introExpr := "''"
	if hasIntro {
		introExpr = "COALESCE(intro,'')"
	}
	seasonExpr := "NULL"
	if hasSeasonID {
		seasonExpr = "season_id"
	}
	epNumExpr := "NULL"
	if hasEpisodeNum {
		epNumExpr = "episode_number"
	}

	vRows, err := tx.QueryContext(ctx, `SELECT id, bvid, COALESCE(ep_id,''), name, upper_name, path, category, `+introExpr+`,
		download_status, cover, valid, is_charge_video, deleted, pubtime, favtime, created_at,
		total_file_size_bytes, skip_reason, `+seasonExpr+`, season_number, `+epNumExpr+`,
		favorite_id, collection_id, submission_id, watch_later_id, source_id, source_type
		FROM video ORDER BY id`)
	if err != nil {
		return fmt.Errorf("read v1 videos: %w", err)
	}
	type vRow struct {
		id              int64
		bvid, epID      string
		name, upperName string
		path, intro     string
		category        int32
		status          int64
		cover, pubtime  string
		createdAt       string
		valid, charge   bool
		deleted         int
		favtime         int64
		sizeBytes       sql.NullInt64
		skipReason      sql.NullString
		seasonID        sql.NullString
		seasonNum       sql.NullInt64
		episodeNum      sql.NullInt64
		newSourceID     sql.NullInt64
	}
	var videos []vRow
	for vRows.Next() {
		var r vRow
		var favID, colID, subID, wlID, srcID, srcType sql.NullInt64
		if err := vRows.Scan(&r.id, &r.bvid, &r.epID, &r.name, &r.upperName, &r.path, &r.category, &r.intro,
			&r.status, &r.cover, &r.valid, &r.charge, &r.deleted, &r.pubtime, &r.favtime, &r.createdAt,
			&r.sizeBytes, &r.skipReason, &r.seasonID, &r.seasonNum, &r.episodeNum,
			&favID, &colID, &subID, &wlID, &srcID, &srcType); err != nil {
			vRows.Close()
			return err
		}
		var mapped int32
		var ok bool
		switch {
		case srcID.Valid && srcType.Valid && srcType.Int64 == 1:
			mapped, ok = idMap[oldSourceKey{BangumiKind, int32(srcID.Int64)}]
		case srcID.Valid && srcType.Valid && srcType.Int64 == 2:
			mapped, ok = idMap[oldSourceKey{PugvKind, int32(srcID.Int64)}]
		case favID.Valid:
			mapped, ok = idMap[oldSourceKey{FavoriteKind, int32(favID.Int64)}]
		case colID.Valid:
			mapped, ok = idMap[oldSourceKey{CollectionKind, int32(colID.Int64)}]
		case subID.Valid:
			mapped, ok = idMap[oldSourceKey{SubmissionKind, int32(subID.Int64)}]
		case wlID.Valid:
			mapped, ok = idMap[oldSourceKey{WatchLaterKind, int32(wlID.Int64)}]
		}
		if ok {
			r.newSourceID = sql.NullInt64{Int64: int64(mapped), Valid: true}
		}
		videos = append(videos, r)
	}
	vRows.Close()
	if err := vRows.Err(); err != nil {
		return err
	}

	type videoIdentity struct {
		sourceID int64
		bvid     string
		epID     string
	}
	seenVideo := map[videoIdentity]bool{}
	var skippedVideoIDs []int64
	for _, r := range videos {
		if r.newSourceID.Valid {
			ident := videoIdentity{sourceID: r.newSourceID.Int64, bvid: r.bvid, epID: r.epID}
			if seenVideo[ident] {
				skippedVideoIDs = append(skippedVideoIDs, r.id)
				continue
			}
			seenVideo[ident] = true
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO video_v2(
			id, source_id, bvid, ep_id, name, upper_name, path, category, intro,
			download_status, cover, valid, is_charge_video, deleted, pubtime, favtime,
			created_at, total_file_size_bytes, skip_reason, season_id, season_number, episode_number
		) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			r.id, r.newSourceID, r.bvid, r.epID, r.name, r.upperName, r.path, r.category, r.intro,
			r.status, r.cover, r.valid, r.charge, r.deleted, r.pubtime, r.favtime,
			r.createdAt, r.sizeBytes, r.skipReason, r.seasonID, r.seasonNum, r.episodeNum); err != nil {
			return fmt.Errorf("insert video_v2 #%d: %w", r.id, err)
		}
	}
	for _, skippedID := range skippedVideoIDs {
		if _, err := tx.ExecContext(ctx, `DELETE FROM page WHERE video_id=?`, skippedID); err != nil {
			return fmt.Errorf("clean orphan pages for duplicate video #%d: %w", skippedID, err)
		}
	}

	if _, err := tx.ExecContext(ctx, `DROP TABLE video`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE video_v2 RENAME TO video`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `CREATE UNIQUE INDEX video_source_identity ON video(source_id, bvid, ep_id)`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `CREATE INDEX video_bvid ON video(bvid)`); err != nil {
		return err
	}

	// Ensure page.duration exists.
	if hasDur, err := tableColumnExists(ctx, tx, "page", "duration"); err != nil {
		return err
	} else if !hasDur {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE page ADD COLUMN duration INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}

	// 3. Rebuild biligo_submission_seasons with remapped submission_id.
	if ok, err := txTableExists(ctx, tx, "biligo_submission_seasons"); err != nil {
		return err
	} else if ok {
		type subSeason struct {
			subID     int32
			seasonKey string
			seasonNum sql.NullInt64
			title     string
			cover     string
		}
		sRows, err := tx.QueryContext(ctx, `SELECT submission_id, season_key, season_number, title, cover FROM biligo_submission_seasons`)
		if err != nil {
			return err
		}
		var seasons []subSeason
		for sRows.Next() {
			var s subSeason
			if err := sRows.Scan(&s.subID, &s.seasonKey, &s.seasonNum, &s.title, &s.cover); err != nil {
				sRows.Close()
				return err
			}
			if mapped, exists := idMap[oldSourceKey{SubmissionKind, s.subID}]; exists {
				s.subID = mapped
				seasons = append(seasons, s)
			}
		}
		sRows.Close()
		if err := sRows.Err(); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DROP TABLE biligo_submission_seasons`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `CREATE TABLE biligo_submission_seasons (
			submission_id INTEGER NOT NULL REFERENCES source(id) ON DELETE CASCADE,
			season_key TEXT NOT NULL,
			season_number INTEGER,
			title TEXT NOT NULL DEFAULT '',
			cover TEXT NOT NULL DEFAULT '',
			PRIMARY KEY(submission_id, season_key),
			UNIQUE(submission_id, season_number)
		)`); err != nil {
			return err
		}
		for _, s := range seasons {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO biligo_submission_seasons(submission_id, season_key, season_number, title, cover) VALUES(?,?,?,?,?)`,
				s.subID, s.seasonKey, s.seasonNum, s.title, s.cover); err != nil {
				return err
			}
		}
	} else {
		if _, err := tx.ExecContext(ctx, `CREATE TABLE biligo_submission_seasons (
			submission_id INTEGER NOT NULL REFERENCES source(id) ON DELETE CASCADE,
			season_key TEXT NOT NULL,
			season_number INTEGER,
			title TEXT NOT NULL DEFAULT '',
			cover TEXT NOT NULL DEFAULT '',
			PRIMARY KEY(submission_id, season_key),
			UNIQUE(submission_id, season_number)
		)`); err != nil {
			return err
		}
	}

	// 4. Remap source IDs in task_queue for active/pending sync and delete tasks.
	if hasQueue, err := txTableExists(ctx, tx, "task_queue"); err != nil {
		return err
	} else if hasQueue {
		taskKinds := map[string]ScanSourceKind{
			SyncFavoriteTask:   FavoriteKind,
			SyncCollectionTask: CollectionKind,
			SyncSubmissionTask: SubmissionKind,
			SyncWatchLaterTask: WatchLaterKind,
			SyncBangumiTask:    BangumiKind,
			SyncPugvTask:       PugvKind,
		}
		for taskType, kind := range taskKinds {
			for oldKey, newID := range idMap {
				if oldKey.kind != kind || oldKey.id == newID {
					continue
				}
				oldStr := strconv.FormatInt(int64(oldKey.id), 10)
				newStr := strconv.FormatInt(int64(newID), 10)
				// Use temporary prefix to avoid unique index collisions during swap.
				if _, err := tx.ExecContext(ctx, `UPDATE task_queue SET dedupe_key='__v2_'||?, task_data=json_set(task_data,'$.source_id',?)
					WHERE task_type=? AND dedupe_key=?`, newStr, newID, taskType, oldStr); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, `UPDATE task_queue SET dedupe_key=substr(dedupe_key,6)
				WHERE task_type=? AND dedupe_key LIKE '__v2_%'`, taskType); err != nil {
				return err
			}
		}
		// Cancel any pending delete_source tasks from v1 whose source_id belonged to old tables.
		if _, err := tx.ExecContext(ctx, `UPDATE task_queue SET status='cancelled', cancel_requested=1, updated_at=CURRENT_TIMESTAMP
			WHERE task_type=? AND status IN ('pending','processing')`, DeleteSourceTask); err != nil {
			return err
		}
		// Drop retry_count column if present.
		if hasRetry, err := tableColumnExists(ctx, tx, "task_queue", "retry_count"); err == nil && hasRetry {
			if _, err := tx.ExecContext(ctx, `ALTER TABLE task_queue DROP COLUMN retry_count`); err != nil {
				return err
			}
		}
	}

	// 5. Drop all obsolete v1 tables.
	for _, table := range []string{
		"favorite", "collection", "submission", "watch_later", "video_source",
		"biligo_source_scan_state", "biligo_page_play_stream_cache", "biligo_page_chapters",
		"config_changes", "image_proxy_cache",
	} {
		if _, err := tx.ExecContext(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
			return fmt.Errorf("drop %s: %w", table, err)
		}
	}

	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO biligo_schema_migrations(version) VALUES (?)`, schemaV2Version); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return nil
}

func txTableExists(ctx context.Context, tx *sql.Tx, name string) (bool, error) {
	var count int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&count)
	return count > 0, err
}
