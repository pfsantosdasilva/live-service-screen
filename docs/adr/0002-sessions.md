# 2. Server-side sessions, and no lockout by name

## Context

Two people control the screens, often from a phone. A lost phone or a changed password must stop working at once.
The leader has to be able to log in during a service, even while someone is guessing passwords.

## Decision

A login makes a random token, kept in a cookie. The database stores only its SHA-256, with the account and an expiry
date. Signed tokens that carry their own data were rejected: ending one before it expires needs a list on the server
anyway, plus a signing key to protect.

Failed logins are counted per client address, never per account. Locking an account after failures would let anyone
who knows its name lock the leader out.

## Consequences

- Logout and password changes take effect on the next request. Each protected request reads the database.
- Someone who uses many addresses gets more guesses. Long passwords, Argon2id and the limit of two hashes at a time
  keep guessing slow.
- A session lasts a year from its last use, so the leader logs in once on a phone. A lost phone stays logged in until
  somebody changes the password of its account, which ends all its sessions.
- People behind the same address, such as the church Wi-Fi, share one count.
- Restoring a backup brings back its passwords and the sessions that had not expired then.
