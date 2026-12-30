-- An announcement keeps its own words, as they belong to one service. SQLite
-- checks the constraints against the rows already there.
ALTER TABLE service_items ADD COLUMN title TEXT CHECK (
    (kind = 'announcement') = (title IS NOT NULL)
);
ALTER TABLE service_items ADD COLUMN text TEXT CHECK (
    (kind = 'announcement') = (text IS NOT NULL)
    AND (kind <> 'announcement' OR (song_id IS NULL AND reference IS NULL))
);
