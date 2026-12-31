-- Only words confirmed as public domain may reach a screen, so a song that is
-- already here starts unconfirmed.
ALTER TABLE songs ADD COLUMN translator TEXT NOT NULL DEFAULT '';
ALTER TABLE songs ADD COLUMN source TEXT NOT NULL DEFAULT '';
ALTER TABLE songs ADD COLUMN public_domain INTEGER NOT NULL DEFAULT 0 CHECK (public_domain IN (0, 1));
-- On a church laptop: copy the library again. An older program may have stored
-- a newer snapshot without these fields.
DELETE FROM replica;
