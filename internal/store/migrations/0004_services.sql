-- A service is what one meeting shows, in order. Items point to songs, so a
-- corrected lyric is seen at once.
CREATE TABLE services (
    id         TEXT PRIMARY KEY,
    title      TEXT NOT NULL,
    date       TEXT NOT NULL,
    version    INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE INDEX services_by_date ON services (date DESC, id);

-- Other kinds of item will have no song. A song in use cannot be deleted.
CREATE TABLE service_items (
    service_id TEXT NOT NULL REFERENCES services (id) ON DELETE CASCADE,
    id         TEXT NOT NULL,
    position   INTEGER NOT NULL,
    kind       TEXT NOT NULL,
    song_id    TEXT REFERENCES songs (id) ON DELETE RESTRICT,
    PRIMARY KEY (service_id, id),
    UNIQUE (service_id, position),
    CHECK (kind <> 'song' OR song_id IS NOT NULL)
);

CREATE INDEX service_items_by_song ON service_items (song_id);

-- The service the control page runs: one row at most.
CREATE TABLE current_service (
    one        INTEGER PRIMARY KEY CHECK (one = 1),
    service_id TEXT NOT NULL REFERENCES services (id) ON DELETE CASCADE
);
