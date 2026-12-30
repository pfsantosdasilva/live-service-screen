package live

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/kv"
	"github.com/pfsantosdasilva/live-service-screen/internal/kvclient"
)

var errDown = errors.New("down")

// fakeKV is a key-value server in memory whose commands can be made to fail.
type fakeKV struct {
	mu         sync.Mutex
	value      []byte
	published  int
	gets, sets int // failures left
	publishErr error
	handler    chan kvclient.Handler
}

func newFake() *fakeKV { return &fakeKV{handler: make(chan kvclient.Handler, 1)} }

func (f *fakeKV) Get(context.Context, string) ([]byte, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.gets > 0 {
		f.gets--
		return nil, false, errDown
	}
	return f.value, f.value != nil, nil
}

func (f *fakeKV) Set(_ context.Context, _ string, v []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sets > 0 {
		f.sets--
		return errDown
	}
	f.value = bytes.Clone(v)
	return nil
}

func (f *fakeKV) Publish(context.Context, string, []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.publishErr != nil {
		return 0, f.publishErr
	}
	f.published++
	return 1, nil
}

func (f *fakeKV) Subscribe(ctx context.Context, h kvclient.Handler, _ ...string) error {
	f.handler <- h
	<-ctx.Done()
	return ctx.Err()
}

func (f *fakeKV) stored() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return string(f.value)
}

func run(t *testing.T, h *Hub) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = h.Run(ctx)
	}()
	t.Cleanup(func() { cancel(); <-done })
}

func next(t *testing.T, ch <-chan State) State {
	t.Helper()
	select {
	case s := <-ch:
		return s
	case <-time.After(2 * time.Second):
		t.Fatal("no state arrived")
		return State{}
	}
}

func eventually(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("condition never held")
		}
	}
}

func encode(t *testing.T, s State) []byte {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// set writes over whatever the hub shows now.
func set(h *Hub, s State) (State, error) {
	return h.SetIf(context.Background(), h.Current().Version, s)
}

func quiet() *slog.Logger { return slog.New(slog.DiscardHandler) }

func TestSetAssignsGrowingVersions(t *testing.T) {
	f := newFake()
	h := NewHub(f, quiet())
	clock := time.UnixMilli(5000)
	h.now = func() time.Time { return clock }

	states, stop := h.Watch()
	defer stop()
	if got := next(t, states); got != nothing {
		t.Fatalf("first state = %+v, want nothing", got)
	}
	for _, want := range []int64{5000, 5001} {
		s, err := set(h, State{Item: "hymn-1", Version: 99999})
		if err != nil || s.Version != want {
			t.Fatalf("Set = %+v, %v; want version %d", s, err, want)
		}
		if got := next(t, states); got != s {
			t.Fatalf("watched %+v, want %+v", got, s)
		}
	}
	if !strings.Contains(f.stored(), `"version":5001`) || f.published != 2 {
		t.Fatalf("stored %s, published %d", f.stored(), f.published)
	}
}

func TestSetIfStale(t *testing.T) {
	f := newFake()
	h := NewHub(f, quiet())
	first, err := h.SetIf(context.Background(), 0, State{Item: "a"})
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []int64{0, first.Version - 1, first.Version + 1} {
		got, err := h.SetIf(context.Background(), expected, State{Item: "b"})
		if !errors.Is(err, ErrStale) || got != first {
			t.Fatalf("SetIf(%d) = %+v, %v; want %+v, ErrStale", expected, got, err, first)
		}
	}
	if h.Current() != first || f.published != 1 || strings.Contains(f.stored(), `"item":"b"`) {
		t.Fatalf("a stale write changed something: %s, published %d", f.stored(), f.published)
	}
}

func TestSetFailures(t *testing.T) {
	f := newFake()
	h := NewHub(f, quiet())
	for name, s := range map[string]State{
		"negative slide": {Slide: -1},
		"long id":        {Item: strings.Repeat("x", maxIDLen+1)},
		"odd id":         {Service: "a b"},
	} {
		if _, err := set(h, s); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}

	f.sets = 1
	if _, err := set(h, State{Item: "a"}); !errors.Is(err, ErrUnavailable) || h.Current() != nothing {
		t.Fatalf("failed SET: error %v, state %+v", err, h.Current())
	}

	f.publishErr = errDown
	s, err := set(h, State{Item: "b"})
	if err != nil || h.Current() != s {
		t.Fatalf("failed PUBLISH: %+v, %v; screens have %+v", s, err, h.Current())
	}
}

func TestSlowWatcherGetsOnlyTheNewest(t *testing.T) {
	h := NewHub(newFake(), quiet())
	states, stop := h.Watch()
	defer stop()
	for v := int64(1); v <= 3; v++ {
		h.apply(State{Slide: int(v), Version: v})
	}
	if got := next(t, states); got.Version != 3 {
		t.Fatalf("got %+v, want version 3", got)
	}
	select {
	case s := <-states:
		t.Fatalf("another state was queued: %+v", s)
	default:
	}
}

func TestPublishedStates(t *testing.T) {
	f := newFake()
	var logs syncBuffer
	h := NewHub(f, slog.New(slog.NewTextHandler(&logs, nil)))
	run(t, h)
	handler := <-f.handler

	handler.Message(stateChannel, encode(t, State{Item: "a", Version: 10}))
	for _, bad := range []string{
		"not json", "{}", `{"version":-1}`, `{"version":9007199254740992}`, `{"version":20,"slide":-1}`,
		`{"version":20,"item":"<b>"}`, `{"version":20,"slide":"1"}`,
		`{"version":20,"item":"` + strings.Repeat("x", maxPayloadLen) + `"}`,
	} {
		handler.Message(stateChannel, []byte(bad))
	}
	handler.Message(stateChannel, encode(t, State{Item: "old", Version: 9}))
	handler.Message(stateChannel, encode(t, State{Item: "same", Version: 10}))

	if got := h.Current(); got.Item != "a" || got.Version != 10 {
		t.Fatalf("state = %+v", got)
	}
	if !strings.Contains(logs.String(), "ignoring a published state") {
		t.Fatal("nothing was logged")
	}
}

func TestSync(t *testing.T) {
	ours := State{Item: "ours", Version: 10}
	tests := []struct {
		name       string
		stored     string
		gets, sets int
		want       string
	}{
		{name: "server forgot", want: "ours"},
		{name: "server is older", stored: `{"item":"older","version":9}`, want: "ours"},
		{name: "server is newer", stored: `{"item":"newer","version":11}`, want: "newer"},
		{name: "server holds rubbish", stored: `rubbish`, want: "ours"},
		{name: "read and write fail first", gets: 1, sets: 1, want: "ours"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake()
			if tt.stored != "" {
				f.value = []byte(tt.stored)
			}
			f.gets, f.sets = tt.gets, tt.sets
			h := NewHub(f, quiet())
			h.apply(ours)
			run(t, h)
			(<-f.handler).Established()

			eventually(t, func() bool {
				return h.Current().Item == tt.want && strings.Contains(f.stored(), `"item":"`+tt.want+`"`)
			})
		})
	}
}

func TestSyncWithNothingWritesNothing(t *testing.T) {
	f := newFake()
	h := NewHub(f, quiet())
	if err := h.sync(context.Background()); err != nil || f.stored() != "" || h.Current() != nothing {
		t.Fatalf("sync: %v, stored %q", err, f.stored())
	}
}

// startKV serves an empty key-value server and returns its address and a stop.
func startKV(t *testing.T, addr string) (string, func()) {
	t.Helper()
	// On a restart, a client that keeps dialing may hold the port for a moment.
	var ln net.Listener
	var err error
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if ln, err = new(net.ListenConfig).Listen(context.Background(), "tcp", addr); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = kv.NewServer(kv.NewStore(kv.StoreOptions{}), kv.ServerOptions{}).Serve(ctx, ln)
	}()
	stop := sync.OnceFunc(func() { cancel(); <-done })
	t.Cleanup(stop)
	return ln.Addr().String(), stop
}

func TestWithServer(t *testing.T) {
	// Reserve an address, to start with the server down.
	addr, stop := startKV(t, "127.0.0.1:0")
	stop()

	client := kvclient.New(kvclient.Options{Addr: addr, MinBackoff: 5 * time.Millisecond, MaxBackoff: 20 * time.Millisecond})
	t.Cleanup(client.Close)
	h := NewHub(client, quiet())
	run(t, h)
	states, unwatch := h.Watch()
	defer unwatch()
	next(t, states)
	if _, err := set(h, State{Item: "lost"}); err == nil {
		t.Fatal("Set succeeded without a server")
	}

	_, stop = startKV(t, addr)
	// The first command may meet the connection that failed above.
	var shown State
	eventually(t, func() bool {
		s, err := set(h, State{Service: "sunday", Item: "hymn-1", Slide: 2})
		shown = s
		return err == nil
	})
	if got := next(t, states); got != shown {
		t.Fatalf("got %+v, want %+v", got, shown)
	}

	// Another writer reaches the screens through the subscription.
	other := kvclient.New(kvclient.Options{Addr: addr})
	t.Cleanup(other.Close)
	theirs := State{Item: "hymn-2", Version: shown.Version + 1}
	eventually(t, func() bool {
		n, err := other.Publish(context.Background(), stateChannel, encode(t, theirs))
		return err == nil && n == 1
	})
	if got := next(t, states); got != theirs {
		t.Fatalf("got %+v, want %+v", got, theirs)
	}

	// A restarted server is empty and gets the state back.
	stop()
	startKV(t, addr)
	reader := kvclient.New(kvclient.Options{Addr: addr})
	t.Cleanup(reader.Close)
	eventually(t, func() bool {
		v, found, err := reader.Get(context.Background(), stateKey)
		return err == nil && found && bytes.Equal(v, encode(t, theirs))
	})
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
