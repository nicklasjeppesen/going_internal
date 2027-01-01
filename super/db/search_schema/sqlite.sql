-- The texts of SearchIndex columns, encrypted in blocks (SQLite).
--
-- source is the index (messages.body_block), and group_id what its rows have in
-- common, such as their chat. A block is made, changed and deleted by Going.
CREATE TABLE IF NOT EXISTS search_blocks (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    source     TEXT NOT NULL,
    group_id   INTEGER NOT NULL DEFAULT 0,
    last_id    INTEGER NOT NULL, -- the highest id of its rows
    row_count  INTEGER NOT NULL,
    version    INTEGER NOT NULL, -- goes up each time the block is written
    key_id     TEXT NOT NULL,    -- the key it is encrypted with
    body       TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS search_blocks_group ON search_blocks (source, group_id, id);
