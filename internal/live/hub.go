package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/kvclient"
)

// The key that holds the state, and the channel that announces its changes.
const (
	stateKey     = "live:state"
	stateChannel = "live:state"
)

const (
	minRetry = 100 * time.Millisecond
	maxRetry = 5 * time.Second
)

var (
	// ErrStale says that the state changed since the version the caller saw.
	ErrStale = errors.New("live: the state has changed")
	// ErrUnavailable says that the key-value server did not take the state.
	ErrUnavailable = errors.New("live: the key-value server is unavailable")
)

// KV is what the hub needs from the key-value client.
type KV interface {
	Get(ctx context.Context, key string) ([]byte, bool, error)
	Set(ctx context.Context, key string, value []byte) error
	Publish(ctx context.Context, channel string, payload []byte) (int, error)
	Subscribe(ctx context.Context, h kvclient.Handler, channels ...string) error
}

// Hub keeps the latest state and hands it to every screen. One subscription to
// the key-value server feeds them all. It is safe for concurrent use.
type Hub struct {
	kv     KV
	log    *slog.Logger
	now    func() time.Time
	resync chan struct{} // one slot: the state must be compared with the server's

	writing  sync.Mutex // one writer at a time, so versions are stored in order
	assigned int64      // highest version given out; guarded by writing

	mu       sync.Mutex // guards the fields below
	latest   State
	watchers map[chan State]struct{}
}

// NewHub returns a Hub that shows nothing until Run hears from the server.
func NewHub(kv KV, log *slog.Logger) *Hub {
	return &Hub{
		kv: kv, log: log, now: time.Now, resync: make(chan struct{}, 1),
		latest: nothing, watchers: map[chan State]struct{}{},
	}
}

// Run follows the key-value server until ctx is done. While the server is away
// the screens keep the last state.
func (h *Hub) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	defer wg.Wait()
	// Apart from the subscription, which must keep reading while this retries.
	wg.Go(func() { h.syncLoop(ctx) })
	return h.kv.Subscribe(ctx, kvclient.Handler{
		Established: func() {
			select {
			case h.resync <- struct{}{}:
			default: // already asked for
			}
		},
		Message: func(_ string, payload []byte) {
			s, err := decode(payload)
			if err != nil {
				h.log.Warn("ignoring a published state", "error", err)
				return
			}
			h.apply(s)
		},
	}, stateChannel)
}

func (h *Hub) syncLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-h.resync:
		}
		for delay := minRetry; ; delay = min(2*delay, maxRetry) {
			err := h.sync(ctx)
			if err == nil || ctx.Err() != nil {
				break
			}
			h.log.Warn("synchronizing the state failed", "error", err, "retry_in", delay)
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
		}
	}
}

// sync runs after every (re)subscription, since messages may have been lost.
// The newer side wins: a restarted key-value server has forgotten the state
// and gets ours, and a restarted web server adopts what is stored.
func (h *Hub) sync(ctx context.Context) error {
	h.writing.Lock()
	defer h.writing.Unlock()

	payload, found, err := h.kv.Get(ctx, stateKey)
	if err != nil {
		return fmt.Errorf("reading the state: %w", err)
	}
	var stored State // version zero if there is none to trust
	if found {
		if s, err := decode(payload); err != nil {
			h.log.Warn("ignoring the stored state", "error", err)
		} else {
			stored = s
			h.apply(s)
		}
	}
	if latest := h.Current(); latest.Version > stored.Version {
		return h.store(ctx, latest)
	}
	return nil
}

// SetIf shows s, whose Version is ignored, if the state still has the expected
// version, and returns s with the version assigned. Otherwise it changes nothing
// and returns the current state with ErrStale.
//
// The state counts as changed once it is stored. If announcing it then fails,
// SetIf still succeeds: the screens of this process get it directly, and any
// other follower reads the key when it subscribes again. If storing fails, the
// error is ErrUnavailable and the server may or may not have the state; the
// screens are not changed, and the caller can safely try again.
func (h *Hub) SetIf(ctx context.Context, expected int64, s State) (State, error) {
	if err := s.validate(); err != nil {
		return State{}, fmt.Errorf("live: %w", err)
	}
	h.writing.Lock()
	defer h.writing.Unlock()

	current := h.Current()
	if current.Version != expected {
		return current, ErrStale
	}

	// The key-value server keeps its data in memory, and this process may
	// restart too, so a plain counter would start again from zero and screens
	// holding a high version would ignore every new slide. Following the clock
	// survives that; previous+1 keeps the order within one millisecond or when
	// the clock steps back.
	s.Version = max(current.Version+1, h.assigned+1, h.now().UnixMilli())
	h.assigned = s.Version
	if err := h.store(ctx, s); err != nil {
		return State{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return s, nil
}

// store needs h.writing.
func (h *Hub) store(ctx context.Context, s State) error {
	payload, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("encoding the state: %w", err)
	}
	if err := h.kv.Set(ctx, stateKey, payload); err != nil {
		return fmt.Errorf("storing the state: %w", err)
	}
	h.apply(s)
	if _, err := h.kv.Publish(ctx, stateChannel, payload); err != nil {
		h.log.Warn("announcing the state failed", "error", err, "version", s.Version)
	}
	return nil
}

// Current returns the state the screens show.
func (h *Hub) Current() State {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.latest
}

// apply gives s to the watchers if it is newer than what they have.
func (h *Hub) apply(s State) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s.Version <= h.latest.Version {
		return
	}
	h.latest = s
	for ch := range h.watchers {
		// A screen only needs the newest state: drop the unread one. With the
		// lock held nobody else sends, so the send never blocks.
		select {
		case <-ch:
		default:
		}
		ch <- s
	}
}

// Watch returns a channel that holds the current state at once and then every
// newer one, skipping those a slow reader had no time for. Call stop when done.
func (h *Hub) Watch() (states <-chan State, stop func()) {
	ch := make(chan State, 1)
	h.mu.Lock()
	defer h.mu.Unlock()
	ch <- h.latest
	h.watchers[ch] = struct{}{}
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.watchers, ch)
	}
}
