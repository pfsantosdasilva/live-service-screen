package kvclient

import (
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/kv"
)

const testDeadline = 5 * time.Second

func listen(t *testing.T, addr string) net.Listener {
	t.Helper()
	// On a restart, a client that keeps dialing may hold the port for a moment.
	for deadline := time.Now().Add(testDeadline); ; time.Sleep(5 * time.Millisecond) {
		ln, err := new(net.ListenConfig).Listen(context.Background(), "tcp", addr)
		if err == nil {
			return ln
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
}

// startKV serves on addr and returns the address and a function that stops it.
func startKV(t *testing.T, addr string) (string, func()) {
	t.Helper()
	ln := listen(t, addr)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = kv.NewServer(kv.NewStore(kv.StoreOptions{}), kv.ServerOptions{}).Serve(ctx, ln)
	}()
	stop := func() { cancel(); <-done }
	t.Cleanup(stop)
	return ln.Addr().String(), stop
}

// fakePeer accepts connections and hands each, numbered from 1, to serve. They
// are all closed at the end of the test.
func fakePeer(t *testing.T, serve func(n int32, nc net.Conn)) (string, *atomic.Int32) {
	t.Helper()
	ln := listen(t, "127.0.0.1:0")
	var accepted atomic.Int32
	var mu sync.Mutex
	var conns []net.Conn
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, nc)
			mu.Unlock()
			n := accepted.Add(1)
			wg.Go(func() { serve(n, nc) })
		}
	})
	t.Cleanup(func() {
		_ = ln.Close()
		mu.Lock()
		for _, nc := range conns {
			_ = nc.Close()
		}
		mu.Unlock()
		wg.Wait()
	})
	return ln.Addr().String(), &accepted
}

func silent(_ int32, nc net.Conn) { _, _ = io.Copy(io.Discard, nc) }

func newClient(t *testing.T, o Options) *Client {
	t.Helper()
	c := New(o)
	t.Cleanup(c.Close)
	return c
}

func receive[T any](t *testing.T, what string, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(testDeadline):
		t.Fatal("timed out waiting for " + what)
		panic("unreachable")
	}
}

type subscription struct {
	established chan struct{}
	messages    chan string
	done        chan error
	cancel      context.CancelFunc
}

func subscribe(t *testing.T, c *Client, channels ...string) *subscription {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s := &subscription{make(chan struct{}, 100), make(chan string, 100), make(chan error, 1), cancel}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		s.done <- c.Subscribe(ctx, Handler{
			Established: func() { s.established <- struct{}{} },
			Message:     func(ch string, p []byte) { s.messages <- ch + "=" + string(p) },
		}, channels...)
	}()
	t.Cleanup(func() { cancel(); <-finished })
	return s
}

func TestCommands(t *testing.T) {
	addr, _ := startKV(t, "127.0.0.1:0")
	c := newClient(t, Options{Addr: addr})
	ctx := t.Context()

	if _, ok, err := c.Get(ctx, "k"); ok || err != nil {
		t.Fatalf("Get = %v, %v", ok, err)
	}
	if err := c.Set(ctx, "k", []byte("v")); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := c.Get(ctx, "k"); string(v) != "v" || !ok || err != nil {
		t.Fatalf("Get = %q, %v, %v", v, ok, err)
	}
	if ok, err := c.Expire(ctx, "k", 60); !ok || err != nil {
		t.Fatalf("Expire = %v, %v", ok, err)
	}
	if n, err := c.Del(ctx, "k", "missing"); n != 1 || err != nil {
		t.Fatalf("Del = %d, %v", n, err)
	}
	if n, err := c.Publish(ctx, "slides", []byte("v")); n != 0 || err != nil {
		t.Fatalf("Publish = %d, %v", n, err)
	}
	// Too large for the server, which answers and closes.
	err := c.Set(ctx, "k", []byte(strings.Repeat("x", 65<<10)))
	if err == nil {
		t.Fatal("no error")
	}
	if err := c.Set(ctx, "k", []byte("v")); err != nil {
		t.Fatalf("after an error: %v", err)
	}
	c.Close()
	if err := c.Set(ctx, "k", nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("after Close: %v", err)
	}
}

func TestConcurrentUse(t *testing.T) {
	addr, _ := startKV(t, "127.0.0.1:0")
	c := newClient(t, Options{Addr: addr})
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			key := strconv.Itoa(i)
			for range 20 {
				err := c.Set(t.Context(), key, []byte(key))
				v, _, err2 := c.Get(t.Context(), key)
				if err != nil || err2 != nil || string(v) != key {
					t.Errorf("key %s: %q, %v, %v", key, v, err, err2)
					return
				}
			}
		})
	}
	wg.Wait()
}

// A late reply must never be read as the answer to the next command.
func TestTimeoutDiscardsConnection(t *testing.T) {
	addr, accepted := fakePeer(t, func(n int32, nc net.Conn) {
		buf := make([]byte, 1024)
		if _, err := nc.Read(buf); err != nil {
			return
		}
		if n == 1 {
			time.Sleep(200 * time.Millisecond)
		}
		_, _ = io.WriteString(nc, ":"+strconv.Itoa(int(n))+"\r\n")
		silent(n, nc)
	})
	c := newClient(t, Options{Addr: addr, Timeout: 100 * time.Millisecond})
	if _, err := c.Publish(t.Context(), "a", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Publish = %v", err)
	}
	if n, err := c.Publish(t.Context(), "a", nil); n != 2 || err != nil || accepted.Load() != 2 {
		t.Fatalf("Publish = %d, %v on %d connections", n, err, accepted.Load())
	}
}

func TestCancelInterruptsCommand(t *testing.T) {
	received := make(chan struct{}, 1)
	addr, _ := fakePeer(t, func(n int32, nc net.Conn) {
		_, _ = nc.Read(make([]byte, 64))
		received <- struct{}{}
		silent(n, nc)
	})
	c := newClient(t, Options{Addr: addr, Timeout: time.Minute})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { _, _, err := c.Get(ctx, "k"); done <- err }()
	receive(t, "the command", received)

	// Waiting for the connection obeys the context too.
	short, stop := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer stop()
	if _, _, err := c.Get(short, "k"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued Get = %v", err)
	}
	cancel()
	if err := receive(t, "Get", done); !errors.Is(err, context.Canceled) {
		t.Fatalf("Get = %v", err)
	}
}

func TestIdleConnectionIsReplaced(t *testing.T) {
	addr, accepted := fakePeer(t, func(_ int32, nc net.Conn) {
		buf := make([]byte, 1024)
		for {
			if _, err := nc.Read(buf); err != nil {
				return
			}
			_, _ = io.WriteString(nc, ":0\r\n")
		}
	})
	c := newClient(t, Options{Addr: addr, MaxIdle: 20 * time.Millisecond})
	for range 2 {
		if _, err := c.Del(t.Context(), "k"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(40 * time.Millisecond)
	}
	if n := accepted.Load(); n != 2 {
		t.Fatalf("%d connections", n)
	}
}

func TestSubscribeAcrossRestart(t *testing.T) {
	addr, stop := startKV(t, "127.0.0.1:0")
	c := newClient(t, Options{
		Addr: addr, PingInterval: 20 * time.Millisecond,
		MinBackoff: 10 * time.Millisecond, MaxBackoff: 50 * time.Millisecond,
	})
	s := subscribe(t, c, "a", "b")

	deliver := func(channel, payload string) {
		t.Helper()
		if n, err := c.Publish(t.Context(), channel, []byte(payload)); n != 1 || err != nil {
			t.Fatalf("Publish = %d, %v", n, err)
		}
		if got := receive(t, "a message", s.messages); got != channel+"="+payload {
			t.Fatalf("got %q", got)
		}
	}
	receive(t, "the subscription", s.established)
	deliver("a", "one")
	time.Sleep(100 * time.Millisecond) // several pings
	deliver("b", "two")

	stop()
	startKV(t, addr)
	receive(t, "the new subscription", s.established)
	// The old command connection is dead: its failure is reported, not retried.
	if _, err := c.Publish(t.Context(), "a", nil); err == nil {
		t.Fatal("no error on the broken connection")
	}
	deliver("a", "three")

	s.cancel()
	if err := receive(t, "Subscribe", s.done); !errors.Is(err, context.Canceled) {
		t.Fatalf("Subscribe = %v", err)
	}
}

// The peer confirms and then never answers a ping.
func TestSubscribeDetectsDeadPeer(t *testing.T) {
	addr, _ := fakePeer(t, func(n int32, nc net.Conn) {
		_, _ = nc.Read(make([]byte, 64))
		_, _ = io.WriteString(nc, "*3\r\n$9\r\nsubscribe\r\n$1\r\na\r\n:1\r\n")
		silent(n, nc)
	})
	c := newClient(t, Options{
		Addr: addr, Timeout: 100 * time.Millisecond, PingInterval: 20 * time.Millisecond,
		MinBackoff: 10 * time.Millisecond,
	})
	s := subscribe(t, c, "a")
	receive(t, "the subscription", s.established)
	receive(t, "the reconnect", s.established)
}

func TestSubscribeUnansweredAndCancel(t *testing.T) {
	addr, accepted := fakePeer(t, silent)
	c := newClient(t, Options{Addr: addr, Timeout: 50 * time.Millisecond, MinBackoff: 10 * time.Millisecond})
	s := subscribe(t, c, "a")
	for end := time.Now().Add(testDeadline); accepted.Load() < 2; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no retry")
		}
	}
	s.cancel()
	if err := receive(t, "Subscribe", s.done); !errors.Is(err, context.Canceled) {
		t.Fatalf("Subscribe = %v", err)
	}
	if len(s.established) != 0 {
		t.Fatal("established without a confirmation")
	}
}

func TestSubscribeRejectsChannels(t *testing.T) {
	c := newClient(t, Options{Addr: "127.0.0.1:1"})
	for name, channels := range map[string][]string{
		"none":     nil,
		"too many": make([]string, kv.MaxChannels+1),
		"too long": {strings.Repeat("x", kv.MaxChannelNameLen+1)},
	} {
		if err := c.Subscribe(t.Context(), Handler{}, channels...); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
