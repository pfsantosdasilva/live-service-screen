# 3. A church laptop with a copy of the library and a mirror of the screen

## Context

The projector must go on when the church loses its internet connection. The laptop beside it is the only machine that
is certainly still reachable then.

## Decision

The laptop runs the same server, with the key-value server inside the process. While online it copies the whole
library as one snapshot, applied in one transaction with the ids and versions of the online server, and mirrors the
live slide from the public event stream. The projector always shows the laptop's own screen, so nothing has to be
switched over when the connection drops.

A full snapshot was preferred to a log of changes: a church library is small, and a copy cannot drift. Replicating in
both directions was rejected as far more than the problem needs.

**The last leader action wins.** An online state reaches the screen only if its version differs from the last one taken
from the online server, so a reconnect that sends the same state never undoes a slide chosen on the laptop.

**Songs and services are read-only on the laptop**, because the next snapshot would replace any change. Choosing the
current service still works, and an unchanged snapshot does not undo the choice.

## Consequences

- A change online to any song or service copies everything again, and brings back the online current service.
- A laptop restarted without internet forgets the slide on screen; the leader picks it again.
- The leader needs a second password, as the church Wi-Fi uses plain http.
- What was shown while offline is sent to the online history once there is internet. This is the one thing that goes
  from the laptop to the server: history is only added to, and one entry per day, service and item makes a repeated
  send harmless, so there is nothing to merge. The laptop keeps the id of the last row sent, and history ids are never
  used again. If the server has an entry already, its time stays.
