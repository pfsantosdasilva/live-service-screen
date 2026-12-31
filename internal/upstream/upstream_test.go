package upstream

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/live"
	"github.com/pfsantosdasilva/live-service-screen/internal/replica"
)

var testToken = strings.Repeat("x", 32)

// screen is a hub without a key-value server.
type screen struct {
	mu    sync.Mutex
	state live.State
	down  bool
}

func (s *screen) Current() live.State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *screen) SetIf(_ context.Context, expected int64, st live.State) (live.State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.down:
		return live.State{}, live.ErrUnavailable
	case expected != s.state.Version:
		return s.state, live.ErrStale
	}
	st.Version = s.state.Version + 1
	s.state = st
	return st, nil
}

// local is a slide chosen on the laptop.
func (s *screen) local(t *testing.T, text string) {
	t.Helper()
	if _, err := s.SetIf(t.Context(), s.Current().Version, live.State{Text: text}); err != nil {
		t.Fatal(err)
	}
}

type memory struct {
	mu      sync.Mutex
	etag    string
	applied int
	err     error
}

func (m *memory) ReplicaApplied(context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.etag, nil
}

func (m *memory) ApplyReplica(_ context.Context, _ replica.Snapshot, etag string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.applied++
	if m.err == nil {
		m.etag = etag
	}
	return m.err
}

func newClient(url string, s Screen, m Copy) *Client {
	return New(Options{URL: url, Token: testToken, Screen: s, Copy: m, Logger: slog.New(slog.DiscardHandler)})
}

func event(version int64, text string) string {
	data, _ := json.Marshal(live.State{Text: text, Version: version})
	return string(data)
}

func TestTake(t *testing.T) {
	type step struct {
		online int64  // version of an online state, or -1 for a slide chosen here
		text   string // of either
		want   string // on the screen afterwards
	}
	tests := []struct {
		name  string
		steps []step
	}{
		{"the same state again does not undo a slide chosen here", []step{
			{10, "online", "online"}, {-1, "here", "here"}, {10, "online", "here"},
		}},
		{"a new online action takes the screen", []step{
			{10, "online", "online"}, {-1, "here", "here"}, {11, "next", "next"},
		}},
		{"an older version after a restore is news too", []step{
			{10, "online", "online"}, {9, "restored", "restored"},
		}},
		{"version zero is ignored", []step{{-1, "here", "here"}, {0, "", "here"}}},
		{"after version zero, the first action online counts", []step{
			{0, "", ""}, {-1, "here", "here"}, {12, "online", "online"},
		}},
		{"restarted without internet, the slide here stays", []step{
			{-1, "here", "here"}, {10, "old", "here"}, {10, "old", "here"}, {11, "new", "new"},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &screen{}
			c := newClient("", s, &memory{})
			for i, step := range tt.steps {
				if step.online < 0 {
					s.local(t, step.text)
				} else if err := c.take(t.Context(), event(step.online, step.text)); err != nil {
					t.Fatal(err)
				}
				if got := s.Current().Text; got != step.want {
					t.Fatalf("step %d: screen shows %q, want %q", i, got, step.want)
				}
			}
		})
	}
}

func TestTakeAgainAfterFailure(t *testing.T) {
	s := &screen{down: true}
	c := newClient("", s, &memory{})
	if err := c.take(t.Context(), event(5, "online")); err == nil {
		t.Fatal("no error while the screen cannot be written")
	}
	s.down = false
	if err := c.take(t.Context(), event(5, "online")); err != nil || s.Current().Text != "online" {
		t.Fatalf("screen = %q, %v", s.Current().Text, err)
	}
}

func TestFollow(t *testing.T) {
	stream := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, body)
		}
	}
	good := "event: state\ndata: " + event(7, "online") + "\n\n"
	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    string // part of the error
		text    string // on the screen afterwards
	}{
		{name: "states and pings", handler: stream("retry: 1\n\nevent: ping\ndata: {}\n\n" + good), want: "ended", text: "online"},
		{name: "garbage is skipped", handler: stream("event: state\ndata: {nonsense\n\nwhat\n\n" + good), want: "ended", text: "online"},
		{name: "line too long", handler: stream("data: " + strings.Repeat("x", maxEventLen+1) + "\n\n" + good), want: "too long"},
		{name: "event too large", handler: stream("event: state\n" + strings.Repeat("data: "+strings.Repeat("x", 1000)+"\n", 20) + good), want: "too large"},
		{name: "not a stream", handler: func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<html>") }, want: "not an event stream"},
		{name: "silence", handler: func(w http.ResponseWriter, r *http.Request) {
			stream("")(w, r)
			_ = http.NewResponseController(w).Flush()
			<-r.Context().Done()
		}, want: "silent"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(tt.handler)
			defer srv.Close()
			s := &screen{}
			c := newClient(srv.URL, s, &memory{})
			c.o.Silence = 200 * time.Millisecond
			err := c.follow(t.Context(), func() {}, func() {})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one with %q", err, tt.want)
			}
			if got := s.Current().Text; got != tt.text {
				t.Fatalf("screen shows %q, want %q", got, tt.text)
			}
		})
	}
}

func TestRedirectRefused(t *testing.T) {
	var followed atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed.Store(true) }))
	defer target.Close()
	srv := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusFound))
	defer srv.Close()

	c := newClient(srv.URL, &screen{}, &memory{})
	for name, err := range map[string]error{
		"copy":   c.copyOnce(t.Context()),
		"mirror": c.follow(t.Context(), func() {}, func() {}),
	} {
		if err == nil || !strings.Contains(err.Error(), "redirected") {
			t.Errorf("%s: error = %v, want a redirect one", name, err)
		}
	}
	if followed.Load() {
		t.Fatal("the redirect was followed, with the tokens")
	}
}

func TestCopyOnce(t *testing.T) {
	var etag, body atomic.Value
	etag.Store(`W/"a"`)
	body.Store(`{"songs":[],"services":[],"current":""}`)
	var headers atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers.Store(r.Header.Clone())
		tag := etag.Load().(string)
		if r.Header.Get("If-None-Match") == strings.TrimPrefix(tag, "W/") {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", tag)
		_, _ = io.WriteString(w, body.Load().(string))
	}))
	defer srv.Close()
	m := &memory{}
	c := newClient(srv.URL, &screen{}, m)
	c.o.AccessClientID, c.o.AccessClientSecret = "test-id", "test-value"
	run := func(wantApplied int) {
		t.Helper()
		if err := c.copyOnce(t.Context()); err != nil {
			t.Fatal(err)
		}
		if m.applied != wantApplied {
			t.Fatalf("applied %d times, want %d", m.applied, wantApplied)
		}
	}
	run(1)
	run(1) // not modified
	h := headers.Load().(http.Header)
	if h.Get("Authorization") != "Bearer "+testToken || h.Get("Cf-Access-Client-Id") != "test-id" ||
		h.Get("Cf-Access-Client-Secret") != "test-value" {
		t.Fatal("the tokens were not sent")
	}

	// An empty snapshot that is refused is not applied again.
	m.err = replica.ErrEmpty
	etag.Store(`"b"`)
	run(2)
	run(2)
	m.err = nil

	etag.Store(`"c"`)
	body.Store(`{"songs":`)
	if err := c.copyOnce(t.Context()); err == nil {
		t.Fatal("a cut snapshot was accepted")
	}
	body.Store(strings.Repeat(" ", replica.MaxSize+1))
	if err := c.copyOnce(t.Context()); err == nil {
		t.Fatal("an oversized snapshot was accepted")
	}
	if m.etag != `"a"` {
		t.Fatalf("applied tag = %s", m.etag)
	}
}
