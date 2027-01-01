-- A photo item keeps the id of its file, which is beside the database, and a
-- caption that may be empty. Items of a copied service share the file. SQLite
-- checks the constraints against the rows already there.
ALTER TABLE service_items ADD COLUMN photo_id TEXT CHECK (
    (kind = 'photo') = (photo_id IS NOT NULL)
    AND (kind <> 'photo' OR song_id IS NULL)
);
ALTER TABLE service_items ADD COLUMN caption TEXT CHECK (
    (kind = 'photo') = (caption IS NOT NULL)
);
