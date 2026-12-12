-- Unified v2 schema for biligo databases.

CREATE TABLE source (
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
);

CREATE TABLE video (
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
);

CREATE UNIQUE INDEX video_source_identity ON video(source_id, bvid, ep_id);
CREATE INDEX video_bvid ON video(bvid);

CREATE TABLE page (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    video_id INTEGER NOT NULL REFERENCES video(id) ON DELETE CASCADE,
    pid INTEGER NOT NULL,
    name TEXT NOT NULL DEFAULT '',
    path TEXT,
    height INTEGER,
    image TEXT,
    cid INTEGER NOT NULL DEFAULT 0,
    duration INTEGER NOT NULL DEFAULT 0,
    download_status INTEGER NOT NULL DEFAULT 0,
    danmaku_last_synced_at TEXT,
    danmaku_sync_generation INTEGER NOT NULL DEFAULT 0,
    danmaku_cid_snapshot INTEGER,
    danmaku_last_write_count INTEGER NOT NULL DEFAULT 0,
    UNIQUE(video_id, pid)
);

CREATE TABLE biligo_submission_seasons (
    submission_id INTEGER NOT NULL REFERENCES source(id) ON DELETE CASCADE,
    season_key TEXT NOT NULL,
    season_number INTEGER,
    title TEXT NOT NULL DEFAULT '',
    cover TEXT NOT NULL DEFAULT '',
    PRIMARY KEY(submission_id, season_key),
    UNIQUE(submission_id, season_number)
);
