-- Keep legacy task payloads and the SeaORM migration ledger intact.
ALTER TABLE task_queue ADD COLUMN public_id TEXT NOT NULL DEFAULT '';
ALTER TABLE task_queue ADD COLUMN dedupe_key TEXT NOT NULL DEFAULT '';
ALTER TABLE task_queue ADD COLUMN priority INTEGER NOT NULL DEFAULT 0;
ALTER TABLE task_queue ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0;
ALTER TABLE task_queue ADD COLUMN max_attempts INTEGER NOT NULL DEFAULT 3;
ALTER TABLE task_queue ADD COLUMN available_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE task_queue ADD COLUMN lease_until INTEGER;
ALTER TABLE task_queue ADD COLUMN lease_token TEXT;
ALTER TABLE task_queue ADD COLUMN cancel_requested INTEGER NOT NULL DEFAULT 0;
ALTER TABLE task_queue ADD COLUMN progress_done INTEGER NOT NULL DEFAULT 0;
ALTER TABLE task_queue ADD COLUMN progress_total INTEGER NOT NULL DEFAULT -1;
ALTER TABLE task_queue ADD COLUMN last_error TEXT NOT NULL DEFAULT '';

-- A copied legacy running job has no biligo lease. Its state and raw data
-- remain intact, and no biligo handler claims unimplemented legacy types.
UPDATE task_queue SET public_id='hei-' || id, dedupe_key='hei-' || id;
CREATE UNIQUE INDEX biligo_task_public_id ON task_queue(public_id);

CREATE TABLE biligo_schema_migrations (
    version TEXT PRIMARY KEY NOT NULL,
    applied_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
