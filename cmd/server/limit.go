package main

import (
	"net"
	"sync"

	"github.com/pfsantosdasilva/live-service-screen/internal/httpapi"
)

const (
	// Room for every screen and 300 other connections. Without a limit, a flood
	// of requests takes all the memory of the container and the server is killed.
	maxConnections = httpapi.DefaultMaxStreams + 300
	// Far more than a browser and Cloudflare send. The default, 1 MiB, lets a
	// few hundred connections take all the memory.
	maxHeaderBytes = 16 << 10
)

// limitListener keeps at most n connections open. The next ones wait to be
// accepted until one closes.
type limitListener struct {
	net.Listener
	slots  chan struct{}
	closed chan struct{}
	close  sync.Once
}

func limit(ln net.Listener, n int) *limitListener {
	return &limitListener{Listener: ln, slots: make(chan struct{}, n), closed: make(chan struct{})}
}

func (l *limitListener) Accept() (net.Conn, error) {
	select {
	case l.slots <- struct{}{}:
	case <-l.closed:
		return nil, net.ErrClosed
	}
	c, err := l.Listener.Accept()
	if err != nil {
		<-l.slots
		return nil, err
	}
	return &limitConn{Conn: c, release: sync.OnceFunc(func() { <-l.slots })}, nil
}

// Close also ends an Accept that waits for a free place.
func (l *limitListener) Close() error {
	l.close.Do(func() { close(l.closed) })
	return l.Listener.Close()
}

type limitConn struct {
	net.Conn
	release func()
}

func (c *limitConn) Close() error {
	defer c.release()
	return c.Conn.Close()
}

// CloseWrite lets net/http send the end of an answer before it closes, so that
// a client still sending gets the answer and not a reset.
func (c *limitConn) CloseWrite() error {
	if w, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return w.CloseWrite()
	}
	return nil
}
