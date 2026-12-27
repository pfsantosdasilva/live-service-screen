//nolint:bodyclose // every response is closed by a test cleanup
package httpapi

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/live"
)

// fakeLive hands out channels like the hub does and counts the open ones.
type fakeLive struct {
	mu       sync.Mutex
	latest   live.State
	watchers map[chan live.State]struct{}
}

func newLive() *fakeLive {
	return &fakeLive{latest: live.State{Blank: true}, watchers: map[chan live.State]struct{}{}}
}

func (f *fakeLive) Watch() (<-chan live.State, func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ch := make(chan live.State, 1)
	ch <- f.latest
	f.watchers[ch] = struct{}{}
	return ch, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.watchers, ch)
	}
}

func (f *fakeLive) show(s live.State) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.latest = s
	for ch := range f.watchers {
		select {
		case <-ch:
		default:
		}
		ch <- s
	}
}

func (f *fakeLive) watching() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.watchers)
}

func streamServer(t *testing.T, d Deps) *httptest.Server {
	t.Helper()
	d.Logger = slog.New(slog.DiscardHandler)
	srv := httptest.NewUnstartedServer(New(d))
	srv.Config.ReadTimeout = 50 * time.Millisecond // must not cut a stream
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

func request(t *testing.T, method, url string) *http.Response {
	t.Helper()
	// Bounds every read, so that a broken stream fails instead of hanging.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, method, url+"/v1/live/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	return res
}

// event returns the next block of the stream, without its blank line.
func event(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	var b strings.Builder
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("reading the stream: %v", err)
		}
		if line == "\n" {
			return b.String()
		}
		b.WriteString(line)
	}
}

func TestStream(t *testing.T) {
	f := newLive()
	srv := streamServer(t, Deps{Live: f})
	res := request(t, http.MethodGet, srv.URL)
	for name, want := range map[string]string{
		"Content-Type": "text/event-stream", "Cache-Control": "no-store, no-transform", "X-Accel-Buffering": "no",
	} {
		if got := res.Header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	r := bufio.NewReader(res.Body)
	if got := event(t, r); got != "retry: 1500\n" {
		t.Fatalf("first block = %q", got)
	}
	want := "event: state\nid: 0\ndata: {\"service\":\"\",\"item\":\"\",\"slide\":0,\"text\":\"\",\"label\":\"\",\"blank\":true,\"version\":0}\n"
	if got := event(t, r); got != want {
		t.Fatalf("snapshot = %q", got)
	}

	time.Sleep(120 * time.Millisecond) // past the read timeout
	f.show(live.State{Service: "sunday", Item: "hymn-1", Slide: 2, Version: 7})
	want = "event: state\nid: 7\ndata: {\"service\":\"sunday\",\"item\":\"hymn-1\",\"slide\":2,\"text\":\"\",\"label\":\"\",\"blank\":false,\"version\":7}\n"
	if got := event(t, r); got != want {
		t.Fatalf("change = %q", got)
	}

	_ = res.Body.Close()
	waitFor(t, func() bool { return f.watching() == 0 })
}

func TestStreamHeartbeat(t *testing.T) {
	srv := streamServer(t, Deps{Live: newLive(), Heartbeat: 20 * time.Millisecond})
	r := bufio.NewReader(request(t, http.MethodGet, srv.URL).Body)
	event(t, r)
	event(t, r)
	for range 2 {
		if got := event(t, r); got != "event: ping\ndata: {}\n" {
			t.Fatalf("got %q, want a ping", got)
		}
	}
}

func TestStreamCap(t *testing.T) {
	f := newLive()
	srv := streamServer(t, Deps{Live: f, MaxStreams: 1})
	first := request(t, http.MethodGet, srv.URL)

	res := request(t, http.MethodGet, srv.URL)
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 503 || res.Header.Get("Retry-After") == "" || !strings.Contains(string(body), `"too_many_streams"`) {
		t.Fatalf("over the cap: %d %s", res.StatusCode, body)
	}

	_ = first.Body.Close()
	waitFor(t, func() bool { return f.watching() == 0 })
	if res := request(t, http.MethodGet, srv.URL); res.StatusCode != 200 {
		t.Fatalf("after one left: %d", res.StatusCode)
	}
}

func TestStreamMethods(t *testing.T) {
	f := newLive()
	srv := streamServer(t, Deps{Live: f})

	res := request(t, http.MethodHead, srv.URL)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" || f.watching() != 0 {
		t.Fatalf("HEAD: %d, %d watching", res.StatusCode, f.watching())
	}
	res = request(t, http.MethodPost, srv.URL)
	if res.StatusCode != 405 || res.Header.Get("Allow") != "GET, HEAD" {
		t.Fatalf("POST: %d, Allow %q", res.StatusCode, res.Header.Get("Allow"))
	}
}

// Without the end of the streams, Shutdown would wait for its whole timeout.
func TestStreamsEndOnShutdown(t *testing.T) {
	closing := make(chan struct{})
	srv := streamServer(t, Deps{Live: newLive(), Closing: closing})
	var readers []*bufio.Reader
	for range 3 {
		r := bufio.NewReader(request(t, http.MethodGet, srv.URL).Body)
		event(t, r)
		event(t, r)
		readers = append(readers, r)
	}

	close(closing)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Config.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	for _, r := range readers {
		// A nil error means the response was ended properly, not cut.
		if _, err := io.ReadAll(r); err != nil {
			t.Fatalf("end of stream: %v", err)
		}
	}
}

func TestStalledScreenIsDropped(t *testing.T) {
	f := newLive()
	srv := streamServer(t, Deps{Live: f, StreamWriteTimeout: 50 * time.Millisecond, Heartbeat: time.Hour})

	conn, err := new(net.Dialer).DialContext(context.Background(), "tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	// A small window, so that the server's buffers fill soon.
	if err := conn.(*net.TCPConn).SetReadBuffer(1024); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "GET /v1/live/stream HTTP/1.1\r\nHost: test\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return f.watching() == 1 })

	// Never read, and keep sending large states until a write has to wait.
	large := strings.Repeat("x", 1<<20)
	version := int64(0)
	waitFor(t, func() bool {
		version++
		f.show(live.State{Item: large, Version: version})
		return f.watching() == 0
	})
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("condition never held")
		}
	}
}
