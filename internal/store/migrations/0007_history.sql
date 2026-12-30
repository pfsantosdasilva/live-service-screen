-- What was shown: one row for an item of a service on one church day. The words
-- are copies and nothing references other tables, so it outlives what it names.
CREATE TABLE history (
    id            INTEGER PRIMARY KEY,
    day           TEXT NOT NULL,
    service_id    TEXT NOT NULL,
    service_title TEXT NOT NULL,
    service_date  TEXT NOT NULL,
    item_id       TEXT NOT NULL,
    kind          TEXT NOT NULL,
    title         TEXT NOT NULL,
    song_id       TEXT NOT NULL,
    reference     TEXT NOT NULL,
    shown_at      INTEGER NOT NULL,
    UNIQUE (day, service_id, item_id)
);
