package auth

import (
	"net/netip"
	"sync"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newClock() *clock { return &clock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)} }

func ip(s string) netip.Addr { return netip.MustParseAddr(s) }

// fail records n failed attempts and reports how many were allowed.
func fail(l *limiter, addr string, n int) (allowed int) {
	for range n {
		if done, _ := l.begin(ip(addr)); done != nil {
			done(true)
			allowed++
		}
	}
	return allowed
}

func TestLimitAndExpiry(t *testing.T) {
	c := newClock()
	l := newLimiter(c.now, 100)

	fail(l, "192.0.2.1", 1)
	c.advance(5 * time.Minute)
	if got := fail(l, "192.0.2.1", 20); got != 9 {
		t.Fatalf("allowed %d more, want 9", got)
	}
	if done, wait := l.begin(ip("192.0.2.1")); done != nil || wait != 10*time.Minute {
		t.Fatalf("wait = %v, want 10m", wait)
	}
	if fail(l, "192.0.2.2", 1) != 1 {
		t.Fatal("another address is limited")
	}
	c.advance(10 * time.Minute)
	if got := fail(l, "192.0.2.1", 5); got != 1 {
		t.Fatalf("allowed %d after the first failure expired, want 1", got)
	}
}

func TestSuccessIsNotCounted(t *testing.T) {
	l := newLimiter(newClock().now, 100)
	for range 50 {
		done, _ := l.begin(ip("192.0.2.1"))
		if done == nil {
			t.Fatal("a successful client was limited")
		}
		done(false)
	}
	if len(l.clients) != 0 {
		t.Fatalf("%d entries kept", len(l.clients))
	}
}

func TestAttemptsAtTheSameTime(t *testing.T) {
	l := newLimiter(newClock().now, 100)
	var mu sync.Mutex
	var held []func(bool)
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			if done, _ := l.begin(ip("192.0.2.1")); done != nil {
				mu.Lock()
				defer mu.Unlock()
				held = append(held, done)
			}
		})
	}
	wg.Wait()
	if len(held) != maxFailures {
		t.Fatalf("%d attempts at once, want %d", len(held), maxFailures)
	}
	if done, wait := l.begin(ip("192.0.2.1")); done != nil || wait != time.Second {
		t.Fatalf("wait = %v while attempts run", wait)
	}
	for _, done := range held {
		done(true)
	}
	if fail(l, "192.0.2.1", 1) != 0 {
		t.Fatal("limit passed")
	}
}

func TestClientKey(t *testing.T) {
	l := newLimiter(newClock().now, 100)
	fail(l, "2001:db8:1:2::1", 10)
	tests := []struct {
		addr    string
		allowed int
	}{
		{"2001:db8:1:2:ffff:ffff:ffff:ffff", 0},
		{"2001:db8:1:3::1", 1},
	}
	for _, tt := range tests {
		if got := fail(l, tt.addr, 1); got != tt.allowed {
			t.Errorf("%s: allowed %d, want %d", tt.addr, got, tt.allowed)
		}
	}
	fail(l, "192.0.2.1", 10)
	if fail(l, "::ffff:192.0.2.1", 1) != 0 {
		t.Error("the IPv4-mapped form has its own count")
	}
}

func TestFullTable(t *testing.T) {
	c := newClock()
	l := newLimiter(c.now, 3)
	fail(l, "192.0.2.1", 10)
	fail(l, "192.0.2.2", 5)
	fail(l, "192.0.2.3", 1)

	// The entry with the fewest failures makes room.
	fail(l, "192.0.2.4", 10)
	if _, ok := l.clients[ip("192.0.2.3")]; ok || len(l.clients) != 3 {
		t.Fatalf("entries = %v", l.clients)
	}
	fail(l, "192.0.2.2", 5)

	// Every entry is blocked: a new address gets in, uncounted.
	if got := fail(l, "192.0.2.9", 30); got != 30 || len(l.clients) != 3 {
		t.Fatalf("allowed %d with %d entries", got, len(l.clients))
	}
	for _, a := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.4"} {
		if fail(l, a, 1) != 0 {
			t.Errorf("the limit of %s was reset", a)
		}
	}

	c.advance(failureWindow)
	if got := fail(l, "192.0.2.9", 30); got != maxFailures || len(l.clients) != 1 {
		t.Fatalf("after expiry: allowed %d with %d entries", got, len(l.clients))
	}
}

func TestRunningAttemptIsNotDropped(t *testing.T) {
	l := newLimiter(newClock().now, 1)
	done, _ := l.begin(ip("192.0.2.1"))
	fail(l, "192.0.2.2", 1)
	if _, ok := l.clients[ip("192.0.2.1")]; !ok || len(l.clients) != 1 {
		t.Fatalf("entries = %v", l.clients)
	}
	done(true)
}
