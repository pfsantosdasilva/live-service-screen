# 1. SQLite for stored data

## Context

Songs, accounts and history must survive a restart. The same program runs on a small server and on a laptop in the
church, where there may be no internet. There is one server process and little data.

## Decision

Keep the data in one SQLite file, through `modernc.org/sqlite`, a driver written in pure Go. The schema is changed
by numbered SQL files embedded in the program and applied at start.

## Consequences

- It stays one static binary, with CGO disabled. There is no database server to install, secure or update.
- SQLite allows one writer at a time. Other writers wait, which is enough for this load.
- Only one machine can use the file, so the server cannot be spread over several.
- An older program refuses a database that a newer one has migrated.
- The driver adds several indirect dependencies and makes the binary larger and the first build slower.
