-- On a church laptop: the tag of the snapshot last copied from the online
-- server. Kept with the data, so that a restart does not copy the same one
-- again over a service chosen offline. Empty everywhere else.
CREATE TABLE replica (
    one  INTEGER PRIMARY KEY CHECK (one = 1),
    etag TEXT NOT NULL
);
