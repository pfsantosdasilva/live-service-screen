# Live Service Screen

A live screen system for church services, written in Go. The worship leader moves song lyrics, Bible verses and
announcements forward from a phone, and the projector and every member's phone follow.

**Status:** built, and being prepared for its first service. There is no public link yet.

How the church team uses it, in Portuguese: [docs/equipe.md](docs/equipe.md).

## Design

- **Live messages:** an in-memory key-value store with publish/subscribe and a simple text protocol, written from
  scratch in Go. No Redis or other message broker.
- **Screens:** the projector page and the members' page receive changes through Server-Sent Events.
- **Control:** only the leader and one backup person can change what is shown.
- **Local mode:** the same program runs on a laptop in the church, so the projector keeps working without internet.

## Run it locally

With Go 1.27.5:

```sh
go run ./cmd/kvd                     # key-value server on 127.0.0.1:6390, keep it running
make dev                             # web server, in another terminal
curl -N http://127.0.0.1:8086/v1/live/stream
```

`make dev` starts only the web server. Without the key-value server it still serves, but `/readyz` answers 503.
`GET /v1/live/stream` sends the current slide state, then each change, as Server-Sent Events.

Two pages follow it: `/telao` for the projector and `/ao-vivo` for members' phones and computers. `/` is the public
page for members: it offers the Android app Culto for download and links to `/ao-vivo` for those on iPhone or a
computer.

`/controle` is the page the worship leader uses on a phone: log in, then move the slides with large buttons and a
preview of the next one. To try it locally, set a password (see [Accounts](#accounts)) and open
`http://127.0.0.1:8086/controle`.

With Docker Compose:

```sh
make up
curl http://127.0.0.1:8086/healthz
make down
```

## Accounts

Only two accounts can control the screens, `lider` and `reserva`. There is no sign-up. Set their passwords (12 to
128 bytes) on the machine that runs the server:

```sh
make up
make password ACCOUNT=lider    # asks twice, without showing what you type
```

`POST /v1/session` with `{"name":"lider","password":"..."}` logs in, `GET` shows who is logged in and `DELETE` logs
out. A session lasts a year from its last use, so whoever uses it stays logged in, and changing a password ends that account's sessions. After 10 failed logins from one
address in 15 minutes, that address has to wait. Over plain http, set `COOKIE_SECURE=false`.

## Control

A logged-in account moves the slides of the current [service](#services). While none is chosen, the order is empty.
The page reads the order again every 15 seconds and when it becomes visible, so a change to the service shows up.

| Route | Body |
| --- | --- |
| `GET /v1/control` | none; returns the current state and the order |
| `POST /v1/control/next`, `POST /v1/control/previous` | `{"version": N}` |
| `POST /v1/control/goto` | `{"version": N, "item": "<item id>", "slide": 0}` |
| `POST /v1/control/blank` | `{"version": N, "blank": true}` |

`version` is the one in the state you saw. If someone else changed the screens since, the answer is 409 with the
current state, and nothing changes. This keeps two people from moving the slides twice.

```sh
curl -c cookies.txt -H 'Content-Type: application/json' \
  -d '{"name":"lider","password":"your password"}' http://127.0.0.1:8086/v1/session
curl -b cookies.txt http://127.0.0.1:8086/v1/control
curl -b cookies.txt -H 'Content-Type: application/json' \
  -d '{"version":0}' http://127.0.0.1:8086/v1/control/next
```

With `make dev`, start it with `COOKIE_SECURE=false` so that curl keeps the cookie over plain http.

## Songs

A logged-in account keeps the song library, on the page `/musicas` (in Portuguese, like every page) or through the API.
Reading needs a login too, because lyrics that are not confirmed as public domain may be copyrighted.

| Route | Body |
| --- | --- |
| `GET /v1/songs?q=&limit=&offset=` | none; searches title, author and lyrics, ignoring accents and case |
| `POST /v1/songs` | `{"title": "...", "author": "...", "translator": "...", "source": "...", "lyrics": "...", "public_domain": true}` |
| `GET /v1/songs/{id}` | none; returns the song and its slides |
| `PUT /v1/songs/{id}` | `{"version": N, ...}` with the fields of `POST`; 409 if someone else changed it |
| `DELETE /v1/songs/{id}` | none |
| `POST /v1/songs/preview` | `{"lyrics": "..."}`; returns the slides without saving |

A blank line in the lyrics starts a new slide, and a slide has at most 4 lines. A line with only `Verso 1`, `Refrão`,
`Ponte` or similar names the stanza below it; a `Refrão` with nothing below it repeats the last one.

`translator`, `source` and `public_domain` are optional; left out, they are empty and `false`, on `PUT` too. Answers
carry them, and lists carry `public_domain`.

### Public domain only

The church has no confirmed lyrics licence, so only the words of public-domain songs reach a screen: the projector, the
members' page and the apps. A song is confirmed with `public_domain: true`, which needs an `author` and a `source`, the
place where the status was checked. In Brazil the author **and** the translator must have died more than 70 years ago,
counted from 1 January of the year after the death. Use the old text, not a modern revision. The server cannot verify
this: it keeps what a logged-in person confirmed.

- A song can be saved without the confirmation, but not added to a service (400 `song_not_public_domain`).
- A service that already has such a song can still be edited and copied. `GET /v1/services/{id}` marks the item with
  `public_domain: false`, and the control order leaves it out, so next, previous and go-to never show it.
- Removing a confirmation does not clear the screens: what is on them stays until the next move. If nothing is left in
  the order, there is no next move: blank the screen.
- Songs saved before this rule start unconfirmed.
- Bible passages and announcements are not affected.

## Services

A service is one meeting: a title, a date and up to 50 items in order. An item is a song of the library, a passage of
the Bible, an announcement or a [photo](#photos), and any may appear twice. The page `/cultos` prepares a service: create it, add songs,
verses and announcements, put them in order and choose it for the control page.

| Route | Body |
| --- | --- |
| `GET /v1/services?limit=&offset=` | none; newest date first, the current one marked |
| `POST /v1/services` | `{"title": "...", "date": "YYYY-MM-DD"}` |
| `GET /v1/services/{id}` | none; returns the service and its items |
| `PUT /v1/services/{id}` | `{"version": N, "title": "...", "date": "...", "items": [{"id": "...", "song_id": "..."}, {"reference": "João 3:16"}, {"announcement": {"title": "...", "text": "..."}}]}` |
| `DELETE /v1/services/{id}` | none |
| `POST /v1/services/{id}/copy` | `{"title": "...", "date": "YYYY-MM-DD"}`; a new service with the same items, not chosen |
| `PUT /v1/services/current` | `{"id": "..."}`; chooses the service the control page runs |
| `POST /v1/bible/preview` | `{"reference": "Sl 23"}`; returns the canonical reference and its slides without saving |

`PUT` replaces all the items at once, so adding, removing and reordering are one change. Send the `id` of an item to
keep it, and none for a new item. Each item has exactly one of `song_id`, `reference` or `announcement` (a photo, its `id` alone); answers give
its `kind` (`song`, `bible`, `announcement` or `photo`) with the one that applies, so it can be sent back unchanged. An item may
keep its `id` while its song, passage or words change, but not its kind: that is refused, and the new thing needs a new
item. If someone else changed the service since `version`, the answer is 409 with the current one. Items point to the
songs, so a corrected lyric is seen at once, and a song in a service cannot be deleted. The body is at most 1 MiB.

An announcement belongs to its service: it has a `title` (one line, at most 200 bytes) and a `text` (at most 2000 bytes
and 20 slides). The text is divided as lyrics are, except that a line over 200 bytes continues on the next slide and no
line names a stanza: `Final` or `10` alone on a line is shown. `POST /v1/songs/preview` with `{"lyrics": "<text>", "announcement": true}`
returns those slides without saving. A refused announcement answers 400 `invalid_announcement` with the field, the
reason and the position.

A reference is written as in Portuguese: `João 3:16`, `jo 3.16`, `1 Co 13:4-7`, `I Coríntios 13`, `Sl 23`,
`Judas 3`. Accents are optional, except that `Jó` (or `job`) is needed for Job, since `jo` is John. A passage is a whole
chapter or a range inside one chapter. It is stored in canonical form, and its text, from the [Bíblia Livre](#bible-text)
in the binary, is read when shown: one slide per verse, a long verse in parts, at most 100 slides. The label of each slide
has the reference and the name of the edition, which the licence asks for, on every screen. A refused reference
answers 400 `invalid_reference` with the reason.

A copy has its own item ids, so changing it leaves the old service as it was. The page `/cultos` offers it as
"Repetir este culto".

## Photos

A logged-in leader can add photos to the current service; each is one slide with an optional caption. There is no page
for it yet.

| Route | What it takes |
| --- | --- |
| `POST /v1/control/photos` | the image as the body, with `Content-Type: image/jpeg` or `image/png`; headers `X-Service-ID` and `X-Service-Version` of the current service, and `X-Photo-Caption`, percent-encoded UTF-8, at most 100 bytes, which may be left out. Answers 201 `{"item": "...", "service": {...}}` |
| `DELETE /v1/control/photos/{item}` | none; removes the item from the current service and blanks the screens if they show it |
| `GET /v1/live/media/{photo}` | public; the JPEG |

The body is at most 4 MiB, the picture at most 4 million pixels and 2560 on a side: resize and rotate before sending.
Every photo is decoded and written again as JPEG, so no metadata, such as where it was taken, is kept. The files are in
`media/` beside the database, at most 500 of them and 300 MiB, and a file is removed when no service has it any more.
They are not in the database backup, and a church laptop does not copy them yet. In an item, `photo` is the id of the
file and `caption` its words; in `PUT /v1/services/{id}` a photo item is sent as its `{"id": "..."}` alone. In the live
state, `image` is the photo id and `label` the caption.

## History

When a move or a jump puts an item on the screens, the server notes it, once per item of a service and per day in
America/Sao_Paulo. The page `/historico` lists it by day.

| Route | Body |
| --- | --- |
| `GET /v1/history?limit=&offset=` | none; newest day first, one entry per day and service, each with its items in the order shown |
| `POST /v1/sync/history` | `{"entries": [...]}`, at most 200 and 512 KiB, from a church laptop (bearer `SYNC_TOKEN`, no session); answers `{"stored": n, "known": n, "ignored": n}`. Each entry has `day`, `service_id`, `service_title`, `service_date`, `item_id`, `kind`, `title`, `song_id`, `reference`, `shown_at`. Invalid or too old ones are ignored |

Kept: the day, the service's id, title and date, the item's kind and title, the song id or Bible reference, and when it
was first shown (UTC). Lyrics and announcement texts are not kept. The words are copies, so they stay after the service
or the song is deleted. Entries older than 2 years are removed when a new one is written. They are part of the database
backup. Writing happens after the answer to the move: if the database fails, the move still works and the entry is
logged as lost.

## Local mode

The same `server` program runs on a laptop next to the projector, with Linux or Windows 10 and 11. With `UPSTREAM_URL` set, it copies the songs,
services and current service from the online server and mirrors the live slide. When the internet drops, the projector,
which always shows the laptop, stays up, and the leader opens the laptop's address on the church Wi-Fi and goes on.

- The key-value server runs inside the process, so there is one program to start; `KV_ADDR` is not used.
- The library is copied from `GET /v1/sync/snapshot`, which needs `Authorization: Bearer $SYNC_TOKEN` and exists only
  where `SYNC_TOKEN` is set. It is applied all or nothing, and only when it changed.
- The last leader action wins: a reconnect does not undo a slide chosen on the laptop.
- What was shown on the laptop alone is sent to the online history with `POST /v1/sync/history`, with the same
  token and only where `SYNC_TOKEN` is set. It goes oldest first in batches of up to 200, after start and then about
  every 30 s (longer while offline). The laptop moves on only after the server confirms a batch, and the server keeps
  one entry per day, service and item, so sending twice adds nothing. Slides mirrored from the site are not sent: the
  server recorded them.
- Songs and services cannot be changed there (409 `local_read_only`).
- `/readyz` does not depend on the online server, and the laptop starts from its last copy with no internet.

| Setting | Meaning |
| --- | --- |
| `SYNC_TOKEN` | At least 32 bytes, the same on both. Empty online: no snapshot or history upload route. |
| `UPSTREAM_URL` | Laptop only. `https://host`; plain http only for loopback. |
| `CF_ACCESS_CLIENT_ID`, `CF_ACCESS_CLIENT_SECRET` | Laptop only, both or neither, for a site behind Cloudflare Access. |

Set-up for the church, in Portuguese: [docs/local.md](docs/local.md). The reasons:
[ADR 3](docs/adr/0003-local-mode.md).

## Android apps

Two native Kotlin apps in [android/](android). The module `core` holds what they share.

- **Culto:** church members follow the slides.
- **Controle:** the pastor or worship leader logs in and moves the slides: next, previous, blank the screen, or tap any
  slide of the order. Songs and services are still prepared in the browser. It is not offered for download on the site.
  The code is public: the login, not the app, is what protects the screens.

With a JDK (17 or newer, CI uses 21; `javac` is needed, a Java runtime alone is not enough) and the Android SDK
(`~/Android/Sdk`, or set `ANDROID_HOME`):

```sh
make android-test    # unit tests and lint
make android-build   # android/<app>/build/outputs/apk/debug/<app>-debug.apk
```

The debug apps use `http://127.0.0.1:8086`; on a USB phone, run `adb reverse tcp:8086 tcp:8086` first. The release
apps use `https://idpbpp-culto.paulofsantos.com`.

### Making a release

The release APKs are signed with one key kept outside the repository. Create it once, in a terminal; it goes to
`~/.idpb/idpb-release.jks`, or to the path in `IDPB_KEYSTORE`:

```sh
scripts/android_release.sh new-key
```

Back up that file and its password. Without both, installed apps can never be updated.

For each release, raise `app.versionCode` and `app.versionName` in
[android/gradle.properties](android/gradle.properties), commit, and run:

```sh
scripts/android_release.sh build    # asks for the password once
```

It writes `dist/culto.apk` and `dist/controle.apk`, checks their signatures and prints their SHA-256 and the
certificate's. It refuses to run while `android/` has uncommitted changes.

The download button on `/` points to `culto.apk` in the latest GitHub release. Attach **only `culto.apk`** to a
release, never `controle.apk`: give that one to the leader directly.

Without the script, `./gradlew assembleRelease` signs only when `IDPB_KEYSTORE`, `IDPB_KEYSTORE_PASSWORD`,
`IDPB_KEY_ALIAS` and `IDPB_KEY_PASSWORD` are set; otherwise the APKs are unsigned.

Settings are listed in [.env.example](.env.example). To run it on a server, see [docs/deploy.md](docs/deploy.md).

## Bible text

The binary carries the Bíblia Livre, copyright © 2018 Diego Santos, Mario Sérgio, e Marco Teles,
<http://sites.google.com/site/biblialivre/>, under [CC BY 3.0 BR](http://creativecommons.org/licenses/by/3.0/br/).
Notes and cross references were removed; [NOTICE](NOTICE) lists every change and the source. The page `/cultos` shows this credit, and the
members' page names the text and its licence.

To rebuild `internal/bible/bible.txt.gz`, extract the USFM files of the source into an empty directory and run, from
the repository root:

```sh
go run ./internal/bible/gen <directory>
```

## Security

Anyone can follow the screens without an account, and nothing about them is stored. Only two accounts can change what
is shown. The project follows common good practice for passwords, sessions, containers and dependencies, and every
change is checked automatically before it is merged. Please report a security problem privately to the repository
owner, not in a public issue.

## License

[MIT](LICENSE), except the Bible text (see above) and the church's logo, which belongs to its owner (see
[NOTICE](NOTICE)).
