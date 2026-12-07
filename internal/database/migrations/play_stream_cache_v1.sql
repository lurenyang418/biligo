-- Playback URLs expire quickly, so keep this cache isolated from hei tables.
CREATE TABLE biligo_page_play_stream_cache (
    page_id INTEGER PRIMARY KEY,
    payload_json TEXT NOT NULL,
    updated_at INTEGER NOT NULL
);
