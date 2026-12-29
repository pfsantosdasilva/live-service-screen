-- The lyrics are kept as pasted; slides are made from them when read. The
-- search columns are lowercase, without accents or punctuation.
CREATE TABLE songs (
    id           TEXT PRIMARY KEY,
    title        TEXT NOT NULL,
    author       TEXT NOT NULL,
    lyrics       TEXT NOT NULL,
    version      INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL,
    search_title TEXT NOT NULL,
    search       TEXT NOT NULL
);

CREATE INDEX songs_by_title ON songs (search_title, id);
