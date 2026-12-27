# Live Service Screen

A live screen system for church services, written in Go. The worship leader moves song lyrics, Bible verses and
announcements forward from a phone, and the projector and every member's phone follow.

**Status:** in progress. There is no public link yet.

## Planned design

- **Live messages:** an in-memory key-value store with publish/subscribe and a simple text protocol, written from
  scratch in Go. No Redis or other message broker.
- **Screens:** the projector page and the members' page receive changes through Server-Sent Events.
- **Control:** only the leader and one backup person can change what is shown.
- **Local mode:** the same program runs on a laptop in the church, so the projector keeps working without internet.

## Run it locally

With Go 1.27.5:

```sh
make dev                             # Ctrl-C stops it
curl http://127.0.0.1:8086/healthz   # in another terminal
```

The key-value server runs on its own with `go run ./cmd/kvd` (127.0.0.1:6390) and also does publish/subscribe.

With Docker Compose:

```sh
make up
curl http://127.0.0.1:8086/healthz
make down
```

Settings are listed in [.env.example](.env.example). To run it on a server, see [docs/deploy.md](docs/deploy.md).

## License

[MIT](LICENSE)
