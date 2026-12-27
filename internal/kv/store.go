// Package kv is our own in-memory key-value store with expiry, and the TCP
// server that exposes it.
package kv

import (
	"bytes"
	"container/heap"
	"errors"
	"sync"
	"time"
)

// Default store limits, sized for a small server.
const (
	DefaultMaxKeys  = 10_000
	DefaultMaxBytes = 32 << 20
)

// maxTTLSeconds (about 100 years) keeps the expiry arithmetic from
// overflowing.
const maxTTLSeconds = 100 * 365 * 24 * 60 * 60

// ErrFull means a Set would pass a limit. The store is left as it was.
var ErrFull = errors.New("kv: store limit reached")

// StoreOptions bounds a Store. A field that is zero or negative takes its
// default.
type StoreOptions struct {
	MaxKeys  int
	MaxBytes int // total bytes of keys and values
	Now      func() time.Time
}

// Store is a map with expiry, safe for concurrent use.
type Store struct {
	maxKeys  int
	maxBytes int
	now      func() time.Time

	mu       sync.Mutex
	entries  map[string]*entry
	expiring expiryHeap // the entries that have an expiry, soonest first
	size     int        // bytes of keys and values held
}

type entry struct {
	key       string
	value     []byte
	expiresAt time.Time // zero: never
	index     int       // position in the heap, -1 when not in it
}

// NewStore returns an empty Store.
func NewStore(o StoreOptions) *Store {
	if o.MaxKeys <= 0 {
		o.MaxKeys = DefaultMaxKeys
	}
	if o.MaxBytes <= 0 {
		o.MaxBytes = DefaultMaxBytes
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Store{maxKeys: o.MaxKeys, maxBytes: o.MaxBytes, now: o.Now, entries: map[string]*entry{}}
}

// Get returns a copy of the value of key.
func (s *Store) Get(key string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.live(key, s.now())
	if e == nil {
		return nil, false
	}
	return bytes.Clone(e.value), true
}

// Set stores a copy of value and removes any expiry of key.
func (s *Store) Set(key string, value []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	old := s.live(key, now)
	keys, size := 1, len(key)+len(value)
	if old != nil {
		keys, size = 0, len(value)-len(old.value)
	}
	// Expired entries the sweep has not reached yet must not take up room.
	// old is not expired, so it cannot be removed here.
	for len(s.entries)+keys > s.maxKeys || s.size+size > s.maxBytes {
		if !s.removeExpired(now) {
			return ErrFull
		}
	}
	s.size += size
	if old == nil {
		s.entries[key] = &entry{key: key, value: bytes.Clone(value), index: -1}
		return nil
	}
	old.value = bytes.Clone(value)
	old.expiresAt = time.Time{}
	if old.index >= 0 {
		heap.Remove(&s.expiring, old.index)
	}
	return nil
}

// Del removes keys and returns how many existed.
func (s *Store) Del(keys ...string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	now, n := s.now(), 0
	for _, key := range keys {
		if e := s.live(key, now); e != nil {
			s.remove(e)
			n++
		}
	}
	return n
}

// Expire makes key expire after seconds, or deletes it at once when seconds is
// not positive. It reports whether the key existed.
func (s *Store) Expire(key string, seconds int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	e := s.live(key, now)
	if e == nil {
		return false
	}
	if seconds <= 0 {
		s.remove(e)
		return true
	}
	e.expiresAt = now.Add(time.Duration(min(seconds, maxTTLSeconds)) * time.Second)
	if e.index < 0 {
		heap.Push(&s.expiring, e)
	} else {
		heap.Fix(&s.expiring, e.index)
	}
	return true
}

// Sweep removes at most limit expired entries, so that keys nobody reads again
// do not stay in memory, and returns how many it removed.
func (s *Store) Sweep(limit int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	now, n := s.now(), 0
	for n < limit && s.removeExpired(now) {
		n++
	}
	return n
}

// live returns the entry of key, removing it first if it has expired.
func (s *Store) live(key string, now time.Time) *entry {
	e := s.entries[key]
	if e != nil && e.expired(now) {
		s.remove(e)
		return nil
	}
	return e
}

func (s *Store) removeExpired(now time.Time) bool {
	if len(s.expiring) == 0 || !s.expiring[0].expired(now) {
		return false
	}
	s.remove(s.expiring[0])
	return true
}

func (s *Store) remove(e *entry) {
	if e.index >= 0 {
		heap.Remove(&s.expiring, e.index)
	}
	s.size -= len(e.key) + len(e.value)
	delete(s.entries, e.key)
}

func (e *entry) expired(now time.Time) bool {
	return !e.expiresAt.IsZero() && !now.Before(e.expiresAt)
}

// expiryHeap implements heap.Interface.
type expiryHeap []*entry

func (h expiryHeap) Len() int           { return len(h) }
func (h expiryHeap) Less(i, j int) bool { return h[i].expiresAt.Before(h[j].expiresAt) }

func (h expiryHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].index, h[j].index = i, j
}

// Push is for container/heap.
func (h *expiryHeap) Push(x any) {
	e := x.(*entry)
	e.index = len(*h)
	*h = append(*h, e)
}

// Pop is for container/heap.
func (h *expiryHeap) Pop() any {
	old := *h
	e := old[len(old)-1]
	old[len(old)-1] = nil // so the entry can be collected
	e.index = -1
	*h = old[:len(old)-1]
	return e
}
