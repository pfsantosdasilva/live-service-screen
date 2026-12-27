package auth

import (
	"net/netip"
	"sync"
	"time"
)

const (
	maxFailures   = 10
	failureWindow = 15 * time.Minute
	maxClients    = 10_000
)

// limiter counts the failed logins of each client address. An attempt holds a
// place until its result is known, so attempts made at the same time cannot
// pass the limit together.
type limiter struct {
	now  func() time.Time
	size int

	mu      sync.Mutex
	clients map[netip.Addr]*client
}

type client struct {
	failures []time.Time // oldest first, only those inside the window
	pending  int
}

func newLimiter(now func() time.Time, size int) *limiter {
	return &limiter{now: now, size: size, clients: map[netip.Addr]*client{}}
}

// clientKey groups IPv6 addresses by /64, which one visitor usually has whole.
func clientKey(a netip.Addr) netip.Addr {
	a = a.Unmap().WithZone("")
	if a.Is6() {
		p, _ := a.Prefix(64) // cannot fail for an IPv6 address
		return p.Addr()
	}
	return a
}

// begin asks for one attempt. If refused, wait says when to try again.
// Otherwise done must be called once, saying whether the attempt failed.
func (l *limiter) begin(addr netip.Addr) (done func(failed bool), wait time.Duration) {
	key := clientKey(addr)
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	c := l.clients[key]
	if c == nil {
		// With no room, which needs thousands of blocked addresses, a new one
		// goes uncounted: refusing it would let an attacker lock the leader out.
		if len(l.clients) >= l.size && !l.makeRoom(now) {
			return func(bool) {}, 0
		}
		c = &client{}
		l.clients[key] = c
	}
	c.expire(now)
	if len(c.failures)+c.pending >= maxFailures {
		if len(c.failures) < maxFailures {
			return nil, time.Second // only until the running attempts end
		}
		return nil, c.failures[0].Add(failureWindow).Sub(now)
	}
	c.pending++

	return func(failed bool) {
		l.mu.Lock()
		defer l.mu.Unlock()
		c.pending--
		if failed {
			now := l.now()
			c.expire(now)
			c.failures = append(c.failures, now)
		}
		if c.pending == 0 && len(c.failures) == 0 {
			delete(l.clients, key)
		}
	}, 0
}

// makeRoom drops the expired entries or, if none is, the one with the fewest
// failures. It never drops a blocked address or one with a running attempt.
func (l *limiter) makeRoom(now time.Time) bool {
	var victim netip.Addr
	fewest := maxFailures
	for key, c := range l.clients {
		c.expire(now)
		if c.pending > 0 {
			continue
		}
		if len(c.failures) == 0 {
			delete(l.clients, key)
		} else if len(c.failures) < fewest {
			victim, fewest = key, len(c.failures)
		}
	}
	if len(l.clients) >= l.size && fewest < maxFailures {
		delete(l.clients, victim)
	}
	return len(l.clients) < l.size
}

func (c *client) expire(now time.Time) {
	for len(c.failures) > 0 && now.Sub(c.failures[0]) >= failureWindow {
		c.failures = c.failures[1:]
	}
}
