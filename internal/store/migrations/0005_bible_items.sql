-- A passage item keeps only its reference; the text is in the binary. SQLite
-- checks the constraint against the rows already there.
ALTER TABLE service_items ADD COLUMN reference TEXT CHECK (
    (kind = 'bible') = (reference IS NOT NULL) AND (kind <> 'bible' OR song_id IS NULL)
);
