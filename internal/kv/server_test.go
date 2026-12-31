package kv

import (
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const testDeadline = 5 * time.Second

type testServer struct {
	*Server
	addr   string
	cancel context.CancelFunc
	done   chan error
}

// stop shuts the server down and returns what Serve returned. It can be called
// again.
func (ts *testServer) stop(t *testing.T) error {
	t.Helper()
	ts.cancel()
	select {
	case err := <-ts.done:
		ts.done <- err
		return err
	case <-time.After(testDeadline):
		t.Fatal("Serve did not return")
		return nil
	}
}

// watchedListener records when each write in progress began, so that a test can
// tell that the server is blocked writing.
type watchedListener struct {
	net.Listener
	writing sync.Map // *watchedConn to time.Time
}

type watchedConn struct {
	net.Conn
	l *watchedListener
}

func (l *watchedListener) Accept() (net.Conn, error) {
	nc, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &watchedConn{nc, l}, nil
}

func (c *watchedConn) Write(p []byte) (int, error) {
	c.l.writing.Store(c, time.Now())
	defer c.l.writing.Delete(c)
	return c.Conn.Write(p)
}

func (l *watchedListener) blocked() (found bool) {
	l.writing.Range(func(_, since any) bool {
		found = time.Since(since.(time.Time)) > 50*time.Millisecond
		return !found
	})
	return found
}

func startServer(t *testing.T, store *Store, o ServerOptions) *testServer {
	t.Helper()
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return serveOn(t, ln, store, o)
}

func serveOn(t *testing.T, ln net.Listener, store *Store, o ServerOptions) *testServer {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ts := &testServer{Server: NewServer(store, o), addr: ln.Addr().String(), cancel: cancel, done: make(chan error, 1)}
	go func() { ts.done <- ts.Serve(ctx, ln) }()
	t.Cleanup(func() { _ = ts.stop(t) })
	return ts
}

func (ts *testServer) dial(t *testing.T) net.Conn {
	t.Helper()
	nc, err := new(net.Dialer).DialContext(t.Context(), "tcp", ts.addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = nc.Close() })
	if err := nc.SetDeadline(time.Now().Add(testDeadline)); err != nil {
		t.Fatal(err)
	}
	return nc
}

func (ts *testServer) connCount() int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return len(ts.conns)
}

func send(t *testing.T, nc net.Conn, s string) {
	t.Helper()
	if _, err := io.WriteString(nc, s); err != nil {
		t.Fatal(err)
	}
}

// expect reads exactly the bytes of want.
func expect(t *testing.T, nc net.Conn, want string) {
	t.Helper()
	got := make([]byte, len(want))
	n, err := io.ReadFull(nc, got)
	if string(got[:n]) != want {
		t.Fatalf("read %q (%v), want %q", got[:n], err, want)
	}
}

func expectClosed(t *testing.T, nc net.Conn) {
	t.Helper()
	b, err := io.ReadAll(nc)
	var ne net.Error
	if len(b) != 0 || (errors.As(err, &ne) && ne.Timeout()) {
		t.Fatalf("read %q, %v; want a closed connection", b, err)
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(testDeadline); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timed out waiting for " + what)
		}
	}
}

func TestServerCommands(t *testing.T) {
	ts := startServer(t, NewStore(StoreOptions{MaxKeys: 2}), ServerOptions{})
	nc := ts.dial(t)
	const arity = "-ERR wrong number of arguments for "
	steps := []struct{ send, want string }{
		{"PING\r\n", "+PONG\r\n"},
		{"ping hello\n", "$5\r\nhello\r\n"},
		{"GET a\r\n", "$-1\r\n"},
		{"*3\r\n$3\r\nSeT\r\n$1\r\na\r\n$3\r\nx y\r\n", "+OK\r\n"},
		{"get a\r\n", "$3\r\nx y\r\n"},
		{"SET b 2\r\n", "+OK\r\n"},
		{"SET c 3\r\n", "-OOM store limit reached\r\n"},
		{"EXPIRE a 100\r\n", ":1\r\n"},
		{"EXPIRE missing 100\r\n", ":0\r\n"},
		{"EXPIRE a soon\r\n", "-ERR value is not an integer or out of range\r\n"},
		{"EXPIRE a 99999999999999999999\r\n", "-ERR value is not an integer or out of range\r\n"},
		{"EXPIRE b 0\r\n", ":1\r\n"},
		{"DEL a b c\r\n", ":1\r\n"},
		{"PING a b\r\n", arity + "'ping' command\r\n"},
		{"GET\r\n", arity + "'get' command\r\n"},
		{"SET a\r\n", arity + "'set' command\r\n"},
		{"DEL\r\n", arity + "'del' command\r\n"},
		{"EXPIRE a\r\n", arity + "'expire' command\r\n"},
		{"NOPE a\r\n", "-ERR unknown command\r\n"},
		{"PING\r\n", "+PONG\r\n"},
	}
	for _, step := range steps {
		send(t, nc, step.send)
		expect(t, nc, step.want)
	}
}

func TestServerPipelining(t *testing.T) {
	ts := startServer(t, NewStore(StoreOptions{}), ServerOptions{})
	nc := ts.dial(t)
	// More replies than one write buffer holds.
	send(t, nc, strings.Repeat("PING\r\n", 2000))
	expect(t, nc, strings.Repeat("+PONG\r\n", 2000))
	// A reply must not wait for the rest of the next command.
	send(t, nc, "PING\r\nPI")
	expect(t, nc, "+PONG\r\n")
	send(t, nc, "NG\r\n")
	expect(t, nc, "+PONG\r\n")
}

func TestServerProtocolErrorCloses(t *testing.T) {
	ts := startServer(t, NewStore(StoreOptions{}), ServerOptions{})
	for name, in := range map[string]string{
		"bad length":            "*x\r\n",
		"line too long":         strings.Repeat("a", 8<<10) + "\r\n",
		"input after the error": "*x\r\n" + strings.Repeat("PING\r\n", 2000),
	} {
		t.Run(name, func(t *testing.T) {
			nc := ts.dial(t)
			send(t, nc, "PING\r\n"+in)
			b, err := io.ReadAll(nc)
			if err != nil || !strings.HasPrefix(string(b), "+PONG\r\n-ERR Protocol error: ") || strings.Count(string(b), "\r\n") != 2 {
				t.Fatalf("read %q, %v", b, err)
			}
		})
	}
}

func TestServerConnectionCap(t *testing.T) {
	ts := startServer(t, NewStore(StoreOptions{}), ServerOptions{MaxConns: 1})
	first := ts.dial(t)
	send(t, first, "PING\r\n")
	expect(t, first, "+PONG\r\n")

	second := ts.dial(t)
	expect(t, second, "-ERR max number of clients reached\r\n")
	expectClosed(t, second)

	_ = first.Close()
	waitFor(t, "the slot to free", func() bool { return ts.connCount() == 0 })
	third := ts.dial(t)
	send(t, third, "PING\r\n")
	expect(t, third, "+PONG\r\n")
}

func TestServerIdleTimeout(t *testing.T) {
	ts := startServer(t, NewStore(StoreOptions{}), ServerOptions{IdleTimeout: 100 * time.Millisecond})
	for name, in := range map[string]string{
		"silent":            "",
		"half-sent inline":  "PI",
		"half-sent array":   "*2\r\n$3\r\nGE",
		"only empty lines ": "\r\n\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			nc := ts.dial(t)
			send(t, nc, in)
			expectClosed(t, nc)
		})
	}
}

// stall leaves the server blocked writing to a client that does not read.
func stall(t *testing.T, ts *testServer) {
	t.Helper()
	nc := ts.dial(t)
	value := strings.Repeat("x", 60<<10)
	send(t, nc, "*3\r\n$3\r\nSET\r\n$1\r\nk\r\n$"+strconv.Itoa(len(value))+"\r\n"+value+"\r\n")
	expect(t, nc, "+OK\r\n")
	// Far more than the socket buffers of both ends can hold.
	send(t, nc, strings.Repeat("GET k\r\n", 600))
}

func TestServerStalledReader(t *testing.T) {
	ts := startServer(t, NewStore(StoreOptions{}), ServerOptions{WriteTimeout: 100 * time.Millisecond})
	stall(t, ts)
	waitFor(t, "the connection to be dropped", func() bool { return ts.connCount() == 0 })
}

func TestServerShutdown(t *testing.T) {
	ts := startServer(t, NewStore(StoreOptions{}), ServerOptions{})
	idle, half := ts.dial(t), ts.dial(t)
	send(t, idle, "PING\r\n")
	expect(t, idle, "+PONG\r\n")
	send(t, half, "PI")
	waitFor(t, "both connections", func() bool { return ts.connCount() == 2 })

	if err := ts.stop(t); err != nil {
		t.Fatalf("Serve = %v", err)
	}
	expectClosed(t, idle)
	expectClosed(t, half)
	if _, err := new(net.Dialer).DialContext(t.Context(), "tcp", ts.addr); err == nil {
		t.Fatal("still accepting after shutdown")
	}
}

func TestServerShutdownCutsStalledClient(t *testing.T) {
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	watched := &watchedListener{Listener: ln}
	ts := serveOn(t, watched, NewStore(StoreOptions{}),
		ServerOptions{WriteTimeout: time.Minute, ShutdownTimeout: 100 * time.Millisecond})
	stall(t, ts)
	waitFor(t, "the server to block", watched.blocked)
	if err := ts.stop(t); !errors.Is(err, ErrForcedShutdown) {
		t.Fatalf("Serve = %v, want ErrForcedShutdown", err)
	}
}

func TestServerSweeps(t *testing.T) {
	store, clock := newTestStore(0, 0)
	for i := range 3 * sweepBatch {
		key := strconv.Itoa(i)
		mustSet(t, store, key, "v")
		store.Expire(key, 1)
	}
	clock.advance(time.Second)
	startServer(t, store, ServerOptions{SweepInterval: time.Millisecond})
	waitFor(t, "the sweep", func() bool {
		store.mu.Lock()
		defer store.mu.Unlock()
		return len(store.entries) == 0
	})
}

func TestServerConcurrentClients(t *testing.T) {
	ts := startServer(t, NewStore(StoreOptions{}), ServerOptions{})
	var wg sync.WaitGroup
	for i := range 16 {
		nc := ts.dial(t)
		wg.Go(func() {
			key := strconv.Itoa(i)
			want := "+OK\r\n$1\r\nv\r\n:1\r\n:1\r\n"
			got := make([]byte, len(want))
			for range 20 {
				_, err := io.WriteString(nc, "SET "+key+" v\r\nGET "+key+"\r\nEXPIRE "+key+" 60\r\nDEL "+key+"\r\n")
				if err == nil {
					_, err = io.ReadFull(nc, got)
				}
				if err != nil || string(got) != want {
					t.Errorf("client %s read %q, %v", key, got, err)
					return
				}
			}
		})
	}
	wg.Wait()
}

// flakyListener fails a few times before it behaves, then reports itself closed.
type flakyListener struct {
	net.Listener
	mu       sync.Mutex
	failures int
}

func (l *flakyListener) Accept() (net.Conn, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.failures > 0 {
		l.failures--
		return nil, errors.New("too many open files")
	}
	return nil, net.ErrClosed
}

func TestServerAcceptErrors(t *testing.T) {
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	flaky := &flakyListener{Listener: ln, failures: 3}
	start := time.Now()
	err = NewServer(NewStore(StoreOptions{}), ServerOptions{}).Serve(t.Context(), flaky)
	if !errors.Is(err, net.ErrClosed) || flaky.failures != 0 {
		t.Fatalf("Serve = %v with %d failures left", err, flaky.failures)
	}
	// 5 + 10 + 20 ms: the loop paused between attempts.
	if d := time.Since(start); d < 35*time.Millisecond {
		t.Fatalf("retried after only %v", d)
	}
}

func TestServerRefusesHTTP(t *testing.T) {
	for _, request := range []string{
		"POST / HTTP/1.1\r\nHost: x\r\n\r\nSET k v\r\n",
		"GET / HTTP/1.1\r\nhost: x\r\n\r\nSET k v\r\n",
	} {
		store := NewStore(StoreOptions{})
		ts := startServer(t, store, ServerOptions{})
		c, err := new(net.Dialer).DialContext(t.Context(), "tcp", ts.addr)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.SetDeadline(time.Now().Add(testDeadline)); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(c, request); err != nil {
			t.Fatal(err)
		}
		// Ends when the server closes, cleanly or by reset.
		_, _ = io.ReadAll(c)
		_ = c.Close()
		if _, ok := store.Get("k"); ok {
			t.Errorf("%q ran a command", request)
		}
		if err := ts.stop(t); err != nil {
			t.Error(err)
		}
	}
}
