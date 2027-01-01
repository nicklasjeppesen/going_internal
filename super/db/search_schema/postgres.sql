-- The texts of SearchIndex columns, encrypted in blocks (PostgreSQL).
--
-- source is the index (messages.body_block), and group_id what its rows have in
-- common, such as their chat. A block is made, changed and deleted by Going.
CREATE TABLE IF NOT EXISTS search_blocks (
    id         BIGSERIAL PRIMARY KEY,
    source     TEXT NOT NULL,
    group_id   BIGINT NOT NULL DEFAULT 0,
    last_id    BIGINT NOT NULL, -- the highest id of its rows
    row_count  INTEGER NOT NULL,
    version    BIGINT NOT NULL, -- goes up each time the block is written
    key_id     TEXT NOT NULL,    -- the key it is encrypted with
    body       TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS search_blocks_group ON search_blocks (source, group_id, id);
