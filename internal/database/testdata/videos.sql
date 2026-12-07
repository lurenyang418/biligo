-- Additional synthetic records for the video listing. Load video_sources.sql first.
CREATE TABLE config_items (key_name TEXT PRIMARY KEY, value_json TEXT NOT NULL);
CREATE TABLE video (
    id INTEGER PRIMARY KEY, bvid TEXT NOT NULL, name TEXT NOT NULL,
    upper_name TEXT NOT NULL DEFAULT '', path TEXT NOT NULL DEFAULT '',
    category INTEGER NOT NULL DEFAULT 0, download_status INTEGER NOT NULL DEFAULT 0,
    cover TEXT NOT NULL DEFAULT '', valid BOOLEAN NOT NULL DEFAULT 1,
    is_charge_video BOOLEAN NOT NULL DEFAULT 0, deleted INTEGER NOT NULL DEFAULT 0,
    pubtime TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL DEFAULT '',
    total_file_size_bytes INTEGER, skip_reason TEXT,
    collection_id INTEGER, favorite_id INTEGER, submission_id INTEGER, watch_later_id INTEGER,
    source_id INTEGER, source_type INTEGER, season_number INTEGER, ep_id TEXT
);
CREATE TABLE page (
    id INTEGER PRIMARY KEY, video_id INTEGER NOT NULL, pid INTEGER NOT NULL,
    name TEXT NOT NULL DEFAULT '', path TEXT, height INTEGER, image TEXT,
    cid INTEGER NOT NULL DEFAULT 0, download_status INTEGER NOT NULL DEFAULT 0,
    danmaku_last_synced_at TEXT, danmaku_sync_generation INTEGER NOT NULL DEFAULT 0,
    danmaku_cid_snapshot INTEGER, danmaku_last_write_count INTEGER NOT NULL DEFAULT 0
);

UPDATE favorite SET download_charge_videos = 1 WHERE id = 1;
INSERT INTO video (id,bvid,name,path,total_file_size_bytes,collection_id,favorite_id,source_id,source_type,is_charge_video,deleted,valid,download_status,skip_reason)
VALUES (1,'BV1','alpha','/alpha',10,9,1,NULL,NULL,1,0,1,0,NULL),
       (2,'BV2','beta','/beta',20,9,NULL,NULL,NULL,1,0,1,0,NULL),
       (3,'BV3','已失效视频','/needle',NULL,NULL,NULL,NULL,NULL,0,0,0,2147483679,'height'),
       (4,'BV4','season','/season',20,NULL,NULL,4,1,1,0,1,0,NULL),
       (5,'BV5','course','/course',20,NULL,NULL,5,2,1,0,1,0,NULL),
       (6,'BV6','deleted','/deleted',50,NULL,NULL,NULL,NULL,0,1,1,0,NULL),
       (7,'BV7','free','/free',10,9,1,NULL,NULL,0,0,1,0,NULL),
       (8,'BV8','standalone','/standalone',30,NULL,NULL,9,1,1,0,1,0,NULL);
INSERT INTO page (id,video_id,pid,name,path,height) VALUES
   (1,1,1,'',NULL,1078),(2,7,1,'',NULL,720),
   (3,3,1,'失效视频','/media/Local Title.mp4',360),(4,3,2,'Later',NULL,480),
   (5,5,1,'',NULL,700),(6,5,2,'',NULL,1100);

UPDATE page SET cid=780 WHERE video_id=5;
UPDATE page SET download_status=7, danmaku_last_synced_at='2026-12-01 00:00:00',
    danmaku_sync_generation=3, danmaku_cid_snapshot=780, danmaku_last_write_count=100 WHERE id=5;
