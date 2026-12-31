# Security

A live screen system for the services of one church, written in Go. Anyone can follow the current slide; two accounts
control it. It runs with Docker Compose on a private server and is reached only through a Cloudflare Tunnel. A copy of
the same program runs on a laptop in the church, for when the internet fails.

The service is not open to the public yet. This page describes the code in this repository.

## Threat model

**Assets worth protecting**
- What the screens show during a service: nobody else may change it.
- The service itself, during a service above all, and the server, which other projects share.
- The two passwords, the sessions, the sync token and the backups.
- The words of songs that are not confirmed as public domain, which must not become public.

**Who is assumed to attack** — anonymous internet users, in volume, who can read this source. Also somebody on the
church Wi-Fi.

**Out of scope** — a compromised Cloudflare, GitHub or server account, a compromised phone or laptop of a leader, and
very large floods, which are left to Cloudflare.

## Intentionally open

- The current slide (`/v1/live/stream`) and the pages. The pages for editing are public HTML with no data in them: the
  data needs a login.
- Members have no account, and nothing about them is stored.

## Safeguards

| Area | Safeguard |
| --- | --- |
| Way in | The containers publish one port, on `127.0.0.1` only. Visitors arrive through the tunnel, which is why `CF-Connecting-IP` can be trusted there. |
| Login | Argon2id, passwords of 12 to 128 characters, at most two checks at a time. After 10 failures in 15 minutes an address waits (`429`). An unknown name takes as long as a wrong password and gets the same answer. |
| Sessions | Random token in a `__Host-` cookie (`HttpOnly`, `Secure`, `SameSite=Strict`); the database keeps only its hash. It ends a year after its last use, on logout, and when the password changes. At most ten for each account. |
| Changes | Every route that changes something needs a session and refuses requests from other sites (`403`), except the history upload, which needs the sync token. |
| Church laptop | `SYNC_TOKEN` of at least 32 bytes, compared in constant time. Without it the sync routes do not exist. Tokens go over HTTPS only and redirects are not followed. |
| Public-domain rule | The server leaves songs that are not confirmed out of the order that moves the screens. |
| Size and load | Bodies have a limit on every route, headers 16 KiB. At most 800 connections, 500 of them screens (`503` beyond that). A screen that stops reading is dropped. |
| Browser | A Content Security Policy that allows only this site's own files, no inline scripts, no framing, `nosniff`, and HSTS for this host where the site is on HTTPS. Text is inserted as text, never as HTML. |
| Database | SQLite, parameters in every query. |
| Key-value server | No published port. It has limits on connections, sizes and keys, and closes a connection that speaks HTTP. |
| Containers | Non-root, read-only, no capabilities, no new privileges, images pinned by digest, limits on memory, CPU, processes and logs. |
| Logs | No passwords, tokens, lyrics or visitor addresses. |
| Android apps | HTTPS only in the release version, no WebView, only the main screen is reachable from other apps, no cloud backup. |
| Data | A script uploads backups to private storage and removes the old ones; restoring is tested in CI. History is kept for two years. |
| Supply chain | `govulncheck` and a secret scan on every change, GitHub Actions pinned by commit with a read-only token, weekly Dependabot updates for Go modules and Actions. |

## Findings from the pre-launch self-review (December 2026)

| Severity | Finding | Fix |
| --- | --- | --- |
| Medium | A large flood of connections or of long headers used up the container's memory, and the server was stopped. | Limits on connections and on the size of headers. |
| Medium | Container logs had no size limit and could fill the disk of the shared server. | Logs are rotated; CI checks that every service has a limit. |
| Low | No HSTS header. | Sent for this host where the site is on HTTPS. |
| Low | On the church laptop, a web page open in its browser could send commands to the internal key-value server. | It closes connections that speak HTTP. |

## Accepted risks

- **A login flood from many addresses can keep a new login out.** Sessions that exist keep working and last a year, so
  a leader is normally logged in already. The church laptop is the way around it.
- **One client can hold every place for screens**, and new screens then wait. The whole church shares one address, so a
  limit for each address would stop real members.
- **The church laptop speaks plain HTTP on the church Wi-Fi.** Somebody on it could read the password or the session. Its
  passwords must differ from the ones online.
- **A lost phone stays logged in** until the password of its account is changed.
- **A stolen sync token** gives the whole library and can add false history. It gives no control of the screens. Change
  it on the server and the laptop if it leaks.
- **The key-value server has no password**: the tunnel container is on the same private network.
- **Restoring a backup brings back its passwords and sessions.** Set the passwords again afterwards.
- **Moving to a new Android phone** may copy the session of the Controle app, as the system's own transfer ignores the
  backup setting on newer versions.
- **The server cannot verify that a song is in the public domain.** It keeps what a logged-in person confirmed.

## Reporting a vulnerability

Please report security problems privately to the repository owner, through the contact on their GitHub profile, rather
than in a public issue. Say what you found, how to reproduce it and what it allows. Reports are answered on a
best-effort basis.
