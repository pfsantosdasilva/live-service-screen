-- The two people who control the screens. An account with no row has no
-- password yet. Times are Unix nanoseconds.
CREATE TABLE accounts (
    name          TEXT PRIMARY KEY CHECK (name IN ('lider', 'reserva')),
    password_hash TEXT NOT NULL,
    updated_at    INTEGER NOT NULL
);

-- Only the hash of a session token is kept: a copy of the database gives no
-- usable cookie.
CREATE TABLE sessions (
    token_hash BLOB PRIMARY KEY,
    account    TEXT NOT NULL REFERENCES accounts (name) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);

CREATE INDEX sessions_by_account ON sessions (account, created_at);
