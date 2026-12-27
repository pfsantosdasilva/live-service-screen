package kv

import (
	"context"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

func bulk(s string) string { return "$" + strconv.Itoa(len(s)) + "\r\n" + s + "\r\n" }

func array(items ...string) string {
	return "*" + strconv.Itoa(len(items)) + "\r\n" + strings.Join(items, "")
}

func wire(args ...string) string {
	for i, a := range args {
		args[i] = bulk(a)
	}
	return array(args...)
}

func message(channel, payload string) string {
	return array(bulk("message"), bulk(channel), bulk(payload))
}

func confirmed(kind, channel string, count int) string {
	return array(bulk(kind), bulk(channel), ":"+strconv.Itoa(count)+"\r\n")
}

func (ts *testServer) subscriber(t *testing.T, channel string) net.Conn {
	t.Helper()
	nc := ts.dial(t)
	send(t, nc, wire("SUBSCRIBE", channel))
	expect(t, nc, confirmed("subscribe", channel, 1))
	return nc
}

func publishTo(t *testing.T, nc net.Conn, channel, payload string, receivers int) {
	t.Helper()
	send(t, nc, wire("PUBLISH", channel, payload))
	expect(t, nc, ":"+strconv.Itoa(receivers)+"\r\n")
}

func (ts *testServer) channelCount() int {
	ts.hub.mu.Lock()
	defer ts.hub.mu.Unlock()
	return len(ts.hub.channels)
}

// smallBuffers keeps the kernel from absorbing what a stalled peer never reads.
type smallBuffers struct{ net.Listener }

func (l smallBuffers) Accept() (net.Conn, error) {
	nc, err := l.Listener.Accept()
	if tcp, ok := nc.(*net.TCPConn); ok {
		_ = tcp.SetWriteBuffer(4 << 10)
	}
	return nc, err
}

func startStallable(t *testing.T, o ServerOptions) *testServer {
	t.Helper()
	ln, err := new(net.ListenConfig).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return serveOn(t, smallBuffers{ln}, NewStore(StoreOptions{}), o)
}

func (ts *testServer) stalledSubscriber(t *testing.T) {
	t.Helper()
	nc := ts.subscriber(t, "slides")
	if err := nc.(*net.TCPConn).SetReadBuffer(4 << 10); err != nil {
		t.Fatal(err)
	}
}

// One subscriber never reads: it is dropped because its queue fills, while the
// write timeout is far too long to be the reason.
func TestPubSubFanOutWithStalledSubscriber(t *testing.T) {
	ts := startStallable(t, ServerOptions{WriteTimeout: time.Minute})
	subs := make([]net.Conn, 200)
	for i := range subs {
		subs[i] = ts.subscriber(t, "slides")
		_ = subs[i].SetDeadline(time.Now().Add(time.Minute))
	}
	ts.stalledSubscriber(t)
	publisher := ts.dial(t)
	_ = publisher.SetDeadline(time.Now().Add(time.Minute))

	payload := strings.Repeat("x", 32<<10)
	want := message("slides", payload)
	for i := 0; ; i++ {
		if i == 200 {
			t.Fatal("the stalled subscriber was never dropped")
		}
		start := time.Now()
		send(t, publisher, wire("PUBLISH", "slides", payload))
		got := make([]byte, len(":200\r\n"))
		if _, err := io.ReadFull(publisher, got); err != nil {
			t.Fatal(err)
		}
		if d := time.Since(start); d > time.Second {
			t.Fatalf("PUBLISH took %v", d)
		}
		for _, nc := range subs {
			expect(t, nc, want)
		}
		if string(got) == ":200\r\n" {
			break
		}
	}
	waitFor(t, "the stalled connection to go", func() bool { return ts.connCount() == len(subs)+1 })
	publishTo(t, publisher, "slides", "after", len(subs))
	for _, nc := range subs {
		expect(t, nc, message("slides", "after"))
	}
}

func TestPubSubWriteTimeoutDrops(t *testing.T) {
	ts := startStallable(t, ServerOptions{WriteTimeout: 100 * time.Millisecond, QueueLen: 1000, QueueBytes: 64 << 20})
	ts.stalledSubscriber(t)
	publisher := ts.dial(t)
	payload := strings.Repeat("x", 60<<10)
	for range 100 {
		send(t, publisher, wire("PUBLISH", "slides", payload))
	}
	waitFor(t, "the drop", func() bool { return ts.connCount() == 1 && ts.channelCount() == 0 })
}

func TestPubSubSameOrderForAll(t *testing.T) {
	ts := startServer(t, NewStore(StoreOptions{}), ServerOptions{QueueLen: 1000})
	a, b := ts.subscriber(t, "slides"), ts.subscriber(t, "slides")
	const each = 100
	done := make(chan struct{})
	for _, p := range []string{"p", "q"} {
		nc := ts.dial(t)
		go func() {
			defer func() { done <- struct{}{} }()
			for i := range each {
				_, _ = io.WriteString(nc, wire("PUBLISH", "slides", p+strconv.Itoa(1000+i)))
			}
			_, _ = io.ReadFull(nc, make([]byte, each*len(":2\r\n")))
		}()
	}
	// Subscribing in the middle of it: the confirmation still comes first.
	late := ts.subscriber(t, "slides")
	<-done
	<-done

	size := len(message("slides", "p1000"))
	read := func(nc net.Conn) string {
		got := make([]byte, 2*each*size)
		if _, err := io.ReadFull(nc, got); err != nil {
			t.Fatal(err)
		}
		return string(got)
	}
	got := read(a)
	if other := read(b); got != other {
		t.Fatal("subscribers saw different orders")
	}
	for _, p := range []string{"p", "q"} {
		last := -1
		for i := range each {
			at := strings.Index(got, message("slides", p+strconv.Itoa(1000+i)))
			if at <= last {
				t.Fatalf("publisher %s message %d is missing or out of order", p, i)
			}
			last = at
		}
	}
	// What the late one got is a tail of what the others got.
	publishTo(t, ts.dial(t), "slides", "zzzzz", 3)
	var tail strings.Builder
	for !strings.HasSuffix(tail.String(), message("slides", "zzzzz")) {
		part := make([]byte, size)
		if _, err := io.ReadFull(late, part); err != nil {
			t.Fatal(err)
		}
		tail.Write(part)
	}
	if !strings.HasSuffix(got+message("slides", "zzzzz"), tail.String()) {
		t.Fatal("late subscriber saw a different order")
	}
}

func TestPubSubModeAndCaps(t *testing.T) {
	ts := startServer(t, NewStore(StoreOptions{}), ServerOptions{})
	nc, publisher := ts.dial(t), ts.dial(t)
	const refused = "-ERR only SUBSCRIBE, UNSUBSCRIBE and PING are allowed while subscribed\r\n"
	step := func(want string, args ...string) {
		t.Helper()
		send(t, nc, wire(args...))
		expect(t, nc, want)
	}
	step(array(bulk("unsubscribe"), "$-1\r\n", ":0\r\n"), "UNSUBSCRIBE")
	step(confirmed("unsubscribe", "a", 0), "UNSUBSCRIBE", "a")
	step("-ERR channel name too long\r\n", "SUBSCRIBE", strings.Repeat("x", MaxChannelNameLen+1))
	step(confirmed("subscribe", "a", 1)+confirmed("subscribe", "b", 2), "SUBSCRIBE", "a", "b")
	step(confirmed("subscribe", "a", 2), "SUBSCRIBE", "a")
	for _, args := range [][]string{{"GET", "k"}, {"SET", "k", "v"}, {"PUBLISH", "a", "m"}} {
		step(refused, args...)
	}
	step(array(bulk("pong"), bulk("")), "PING")
	step(array(bulk("pong"), bulk("hi")), "PING", "hi")

	many := []string{"SUBSCRIBE"}
	for i := range MaxChannels - 1 { // two more than the cap, with a and b
		many = append(many, "c"+strconv.Itoa(i))
	}
	step("-ERR too many channels\r\n", many...)
	publishTo(t, publisher, "c0", "m", 0)

	step(confirmed("unsubscribe", "a", 1), "UNSUBSCRIBE", "a")
	publishTo(t, publisher, "a", "gone", 0)
	publishTo(t, publisher, "b", "kept", 1)
	expect(t, nc, message("b", "kept"))
	step(confirmed("unsubscribe", "b", 0), "UNSUBSCRIBE")
	step("+OK\r\n", "SET", "k", "v")
	step("+PONG\r\n", "PING")
	publishTo(t, publisher, "b", "gone", 0)
	step(confirmed("subscribe", "a", 1), "SUBSCRIBE", "a")

	// A protocol error while subscribed is still reported.
	send(t, nc, "*x\r\n")
	b, err := io.ReadAll(nc)
	if err != nil || !strings.HasPrefix(string(b), "-ERR Protocol error: ") {
		t.Fatalf("read %q, %v", b, err)
	}
}

func TestPubSubCleanup(t *testing.T) {
	ts := startServer(t, NewStore(StoreOptions{}), ServerOptions{IdleTimeout: 300 * time.Millisecond})
	gone, idle, alive := ts.subscriber(t, "a"), ts.subscriber(t, "b"), ts.subscriber(t, "c")
	_ = gone.Close()
	for range 8 { // longer than the idle timeout in all
		time.Sleep(50 * time.Millisecond)
		send(t, alive, "PING\r\n")
		expect(t, alive, array(bulk("pong"), bulk("")))
	}
	expectClosed(t, idle)
	waitFor(t, "cleanup", func() bool { return ts.connCount() == 1 && ts.channelCount() == 1 })
}

func TestPubSubShutdown(t *testing.T) {
	ts := startServer(t, NewStore(StoreOptions{}), ServerOptions{})
	a, b := ts.subscriber(t, "slides"), ts.subscriber(t, "slides")
	if err := ts.stop(t); err != nil {
		t.Fatalf("Serve = %v", err)
	}
	expectClosed(t, a)
	expectClosed(t, b)
	if n := ts.channelCount(); n != 0 {
		t.Fatalf("%d channels left", n)
	}
}
