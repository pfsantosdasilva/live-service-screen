package kv

import (
	"bytes"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (f *fakeClock) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *fakeClock) advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(d)
}

func newTestStore(maxKeys, maxBytes int) (*Store, *fakeClock) {
	clock := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	return NewStore(StoreOptions{MaxKeys: maxKeys, MaxBytes: maxBytes, Now: clock.Now}), clock
}

func mustSet(t *testing.T, s *Store, key, value string) {
	t.Helper()
	if err := s.Set(key, []byte(value)); err != nil {
		t.Fatalf("Set(%q): %v", key, err)
	}
}

func wantValue(t *testing.T, s *Store, key, want string, found bool) {
	t.Helper()
	got, ok := s.Get(key)
	if ok != found || string(got) != want {
		t.Fatalf("Get(%q) = %q, %v; want %q, %v", key, got, ok, want, found)
	}
}

func TestStoreSetGetDel(t *testing.T) {
	s, _ := newTestStore(0, 0)
	wantValue(t, s, "a", "", false)
	mustSet(t, s, "a", "1")
	mustSet(t, s, "b", "")
	wantValue(t, s, "a", "1", true)
	wantValue(t, s, "b", "", true)
	mustSet(t, s, "a", "2")
	wantValue(t, s, "a", "2", true)
	if n := s.Del("a", "a", "b", "missing"); n != 2 {
		t.Fatalf("Del = %d, want 2", n)
	}
	wantValue(t, s, "a", "", false)
	if s.size != 0 {
		t.Fatalf("size = %d, want 0", s.size)
	}
}

func TestStoreCopiesValues(t *testing.T) {
	s, _ := newTestStore(0, 0)
	in := []byte("abc")
	if err := s.Set("k", in); err != nil {
		t.Fatal(err)
	}
	in[0] = 'x'
	out, _ := s.Get("k")
	out[1] = 'x'
	if got, _ := s.Get("k"); !bytes.Equal(got, []byte("abc")) {
		t.Fatalf("stored value changed to %q", got)
	}
}

func TestStoreExpire(t *testing.T) {
	tests := []struct {
		name    string
		seconds int64
		after   time.Duration
		found   bool
	}{
		{"before", 10, 10*time.Second - time.Nanosecond, true},
		{"at the instant", 10, 10 * time.Second, false},
		{"zero deletes", 0, 0, false},
		{"negative deletes", -1, 0, false},
		{"huge does not overflow", 1<<63 - 1, 24 * time.Hour, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, clock := newTestStore(0, 0)
			mustSet(t, s, "k", "v")
			if !s.Expire("k", tt.seconds) {
				t.Fatal("Expire = false for an existing key")
			}
			clock.advance(tt.after)
			want := ""
			if tt.found {
				want = "v"
			}
			wantValue(t, s, "k", want, tt.found)
		})
	}
}

func TestStoreExpiryIsForgotten(t *testing.T) {
	s, clock := newTestStore(0, 0)
	if s.Expire("missing", 1) {
		t.Fatal("Expire = true for a missing key")
	}
	mustSet(t, s, "k", "v")
	s.Expire("k", 1)
	mustSet(t, s, "k", "w") // Set clears the expiry
	clock.advance(time.Hour)
	wantValue(t, s, "k", "w", true)

	s.Expire("k", 1)
	s.Expire("k", 100) // a later call replaces the earlier one
	clock.advance(50 * time.Second)
	wantValue(t, s, "k", "w", true)
	clock.advance(50 * time.Second)
	if s.Del("k") != 0 || s.Expire("k", 1) {
		t.Fatal("an expired key still counts as existing")
	}
}

func TestStoreSweepIsBounded(t *testing.T) {
	s, clock := newTestStore(0, 0)
	for i := range 10 {
		key := strconv.Itoa(i)
		mustSet(t, s, key, "v")
		s.Expire(key, int64(10-i)) // inserted in reverse expiry order
	}
	mustSet(t, s, "stays", "v")
	clock.advance(5 * time.Second)
	for _, want := range []int{3, 2, 0} {
		if n := s.Sweep(3); n != want {
			t.Fatalf("Sweep = %d, want %d", n, want)
		}
	}
	clock.advance(time.Hour)
	if n := s.Sweep(100); n != 5 {
		t.Fatalf("Sweep = %d, want 5", n)
	}
	if len(s.entries) != 1 || len(s.expiring) != 0 || s.size != len("stays")+1 {
		t.Fatalf("left %d entries, %d expiring, %d bytes", len(s.entries), len(s.expiring), s.size)
	}
}

func TestStoreLimits(t *testing.T) {
	tests := []struct {
		name       string
		keys, size int
		key, value string
		full       bool
	}{
		{"new key over the count", 2, 100, "c", "1", true},
		{"replacing at the count", 2, 100, "a", "22", false},
		{"new key over the bytes", 10, 7, "c", "333", true},
		{"new key fits the bytes exactly", 10, 7, "c", "33", false},
		{"replacement over the bytes", 10, 7, "a", "55555", true},
		{"smaller replacement", 10, 4, "a", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := newTestStore(tt.keys, tt.size)
			mustSet(t, s, "a", "1")
			mustSet(t, s, "b", "1")
			err := s.Set(tt.key, []byte(tt.value))
			if errors.Is(err, ErrFull) != tt.full {
				t.Fatalf("error = %v, want full = %v", err, tt.full)
			}
			if tt.full {
				wantValue(t, s, "a", "1", true)
				wantValue(t, s, "b", "1", true)
			}
		})
	}
}

func TestStoreExpiredEntriesMakeRoom(t *testing.T) {
	s, clock := newTestStore(2, 100)
	mustSet(t, s, "a", "1")
	mustSet(t, s, "b", "1")
	s.Expire("a", 1)
	clock.advance(time.Second)
	mustSet(t, s, "c", "1") // nothing read or swept "a" before this
	wantValue(t, s, "b", "1", true)
	wantValue(t, s, "c", "1", true)
}

func TestStoreConcurrent(_ *testing.T) {
	s := NewStore(StoreOptions{MaxKeys: 4})
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			key := strconv.Itoa(i % 6)
			for range 200 {
				_ = s.Set(key, []byte("v"))
				s.Get(key)
				s.Expire(key, 60)
				s.Sweep(2)
				s.Del(key)
			}
		})
	}
	wg.Wait()
}
