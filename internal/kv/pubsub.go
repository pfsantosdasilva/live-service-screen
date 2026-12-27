package kv

import (
	"slices"
	"sync"
	"sync/atomic"

	"github.com/pfsantosdasilva/live-service-screen/internal/resp"
)

// Pub/sub limits. MaxChannels is what one SUBSCRIBE command can carry, so a
// client can always subscribe to everything it wants in one step.
const (
	MaxChannels       = resp.DefaultMaxArgs - 1
	MaxChannelNameLen = 128
)

// Default bounds of a subscriber's outgoing queue. Payloads can be 64 KiB, so
// the count alone would allow 256 connections to pin 512 MiB; the byte bound
// keeps the worst case at 64 MiB. The count leaves room for the confirmations
// of MaxChannels.
const (
	DefaultQueueLen   = 32
	DefaultQueueBytes = 256 << 10
)

// hub knows who listens to what. Its lock is held while a message or a
// confirmation is queued, which gives every subscriber of a channel the same
// order and puts the confirmation before the channel's first message. Nothing
// done under it waits for a network.
type hub struct {
	mu       sync.Mutex
	channels map[string]map[*subscriber]struct{}
}

func newHub() *hub { return &hub{channels: map[string]map[*subscriber]struct{}{}} }

// subscriber is the state of a connection that has at least one subscription.
// All its output goes through out, written by one goroutine.
type subscriber struct {
	out      chan push
	done     chan struct{} // closed when the writer has returned
	queued   atomic.Int64  // payload bytes in out or being written
	maxBytes int64
	kill     func() // closes the connection

	channels map[string]struct{} // guarded by hub.mu
	dropped  bool                // guarded by hub.mu
}

type push struct {
	r    reply
	size int // payload bytes
}

// offer queues without waiting and is called with hub.mu held. A subscriber
// that cannot keep up is disconnected rather than skipped: it then reconnects
// and reads the current state again, which is simpler and safer than a gap it
// does not know about.
func (s *subscriber) offer(p push) bool {
	if s.dropped {
		return false
	}
	// An empty queue takes any one message, and confirmations carry no payload.
	if q := s.queued.Load(); q == 0 || p.size == 0 || q+int64(p.size) <= s.maxBytes {
		s.queued.Add(int64(p.size))
		select {
		case s.out <- p:
			return true
		default:
		}
	}
	s.dropped = true
	s.kill()
	return false
}

// publish returns how many subscribers the message was queued for. The payload
// is shared by all of them, so the caller must never change it.
func (h *hub) publish(channel, payload []byte) int {
	p := push{size: len(payload), r: func(w *resp.Writer) {
		w.WriteArrayHeader(3)
		w.WriteBulk([]byte("message"))
		w.WriteBulk(channel)
		w.WriteBulk(payload)
	}}
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for s := range h.channels[string(channel)] {
		if s.offer(p) {
			n++
		}
	}
	return n
}

// subscribe adds all the names, or none when that would pass MaxChannels.
func (h *hub) subscribe(s *subscriber, names []string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	added := map[string]struct{}{}
	for _, name := range names {
		if _, ok := s.channels[name]; !ok {
			added[name] = struct{}{}
		}
	}
	if len(s.channels)+len(added) > MaxChannels {
		return false
	}
	for _, name := range names {
		s.channels[name] = struct{}{}
		if h.channels[name] == nil {
			h.channels[name] = map[*subscriber]struct{}{}
		}
		h.channels[name][s] = struct{}{}
		s.offer(push{r: confirmation("subscribe", &name, len(s.channels))})
	}
	return true
}

// unsubscribe removes the names, or everything when there are none, and returns
// how many subscriptions are left.
func (h *hub) unsubscribe(s *subscriber, names []string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(names) == 0 {
		names = s.names()
	}
	for _, name := range names {
		h.remove(s, name)
		s.offer(push{r: confirmation("unsubscribe", &name, len(s.channels))})
	}
	return len(s.channels)
}

func (h *hub) leave(s *subscriber) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, name := range s.names() {
		h.remove(s, name)
	}
}

func (h *hub) remove(s *subscriber, name string) {
	delete(s.channels, name)
	delete(h.channels[name], s)
	if len(h.channels[name]) == 0 {
		delete(h.channels, name)
	}
}

func (s *subscriber) names() []string {
	names := make([]string, 0, len(s.channels))
	for name := range s.channels {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// confirmation is the reply to (un)subscribing; a nil name is sent as null.
func confirmation(kind string, name *string, count int) reply {
	return func(w *resp.Writer) {
		w.WriteArrayHeader(3)
		w.WriteBulk([]byte(kind))
		if name == nil {
			w.WriteNull()
		} else {
			w.WriteBulk([]byte(*name))
		}
		w.WriteInteger(int64(count))
	}
}
