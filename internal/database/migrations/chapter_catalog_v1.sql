CREATE TABLE biligo_page_chapters (
    page_id INTEGER PRIMARY KEY REFERENCES page(id) ON DELETE CASCADE,
    source_page_id INTEGER NOT NULL REFERENCES page(id) ON DELETE CASCADE,
    start_ms INTEGER NOT NULL CHECK (start_ms >= 0),
    end_ms INTEGER NOT NULL CHECK (end_ms > start_ms)
);
CREATE INDEX biligo_page_chapters_source ON biligo_page_chapters(source_page_id);
