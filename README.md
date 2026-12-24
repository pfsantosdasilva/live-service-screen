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

## License

[MIT](LICENSE)
