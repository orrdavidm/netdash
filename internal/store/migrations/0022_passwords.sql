-- Signing in with a password on the home network, where Tailscale can't say
-- who someone is. Only a login that has a role can have a password, and
-- taking the role away takes the password and the sessions with it, so giving
-- the role back doesn't bring an old password back.
CREATE TABLE passwords (
    login  TEXT PRIMARY KEY COLLATE NOCASE REFERENCES roles (login) ON DELETE CASCADE,
    hash   TEXT NOT NULL,   -- argon2id, with its salt and parameters
    set_at INTEGER NOT NULL -- Unix milliseconds
) STRICT;

-- Browsers that signed in. Only a hash of the cookie is kept, so the database
-- can't be used to sign in.
CREATE TABLE sessions (
    id         INTEGER PRIMARY KEY,
    token_hash BLOB NOT NULL UNIQUE,
    login      TEXT NOT NULL COLLATE NOCASE REFERENCES passwords (login) ON DELETE CASCADE,
    created_at INTEGER NOT NULL, -- Unix milliseconds
    expires_at INTEGER NOT NULL  -- Unix milliseconds
) STRICT;

CREATE INDEX sessions_login ON sessions (login);
