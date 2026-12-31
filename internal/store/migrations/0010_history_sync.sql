-- A church laptop sends its history to the online server and remembers the id
-- of the last row sent, so an id must never be used again, even after retention
-- removes the newest rows. SQLite promises that only with AUTOINCREMENT, which
-- a table gets when it is made.
CREATE TABLE history_new (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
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
INSERT INTO history_new SELECT * FROM history;
DROP TABLE history;
ALTER TABLE history_new RENAME TO history;
-- Empty until something was sent.
CREATE TABLE history_sent (
    one     INTEGER PRIMARY KEY CHECK (one = 1),
    last_id INTEGER NOT NULL
);
