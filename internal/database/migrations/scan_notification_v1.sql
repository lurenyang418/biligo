CREATE TABLE biligo_scan_notification_members (
    task_id TEXT PRIMARY KEY,
    batch_id TEXT NOT NULL,
    status TEXT NOT NULL
);

CREATE INDEX biligo_scan_notification_batch ON biligo_scan_notification_members(batch_id, status);
CREATE TABLE biligo_scan_notification_videos (
    task_id TEXT NOT NULL REFERENCES biligo_scan_notification_members(task_id) ON DELETE CASCADE,
    video_id INTEGER NOT NULL,
    PRIMARY KEY (task_id, video_id)
);

CREATE TRIGGER biligo_scan_notification_outcome AFTER UPDATE OF status ON task_queue
WHEN NEW.status <> OLD.status
BEGIN
    UPDATE biligo_scan_notification_members SET status=NEW.status WHERE task_id=NEW.public_id;
END;
