package store

const schemaSQL = `
CREATE TABLE IF NOT EXISTS blobs (
    hash       TEXT PRIMARY KEY,
    kind       TEXT NOT NULL,
    ext        TEXT NOT NULL,
    size_bytes INTEGER NOT NULL,
    width      INTEGER NOT NULL DEFAULT 0,
    height     INTEGER NOT NULL DEFAULT 0,
    ref_count  INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS items (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    content_hash    TEXT NOT NULL UNIQUE,
    kind            TEXT NOT NULL,
    title           TEXT NOT NULL,
    inline_text     TEXT,
    file_paths_json TEXT,
    blob_hash       TEXT REFERENCES blobs(hash),
    hex_color       TEXT,
    source_app_id   TEXT NOT NULL DEFAULT '',
    source_app_name TEXT NOT NULL DEFAULT '',
    source_app_path TEXT NOT NULL DEFAULT '',
    pin_key         TEXT UNIQUE,
    first_copied_at INTEGER NOT NULL,
    last_copied_at  INTEGER NOT NULL,
    copy_count      INTEGER NOT NULL DEFAULT 1
);

CREATE INDEX IF NOT EXISTS idx_items_kind_last ON items(kind, last_copied_at DESC);
CREATE INDEX IF NOT EXISTS idx_items_last ON items(last_copied_at DESC);
CREATE INDEX IF NOT EXISTS idx_items_first ON items(first_copied_at DESC);
CREATE INDEX IF NOT EXISTS idx_items_count ON items(copy_count DESC, last_copied_at DESC);
CREATE INDEX IF NOT EXISTS idx_items_pin ON items(pin_key) WHERE pin_key IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_items_blob ON items(blob_hash) WHERE blob_hash IS NOT NULL;
`
