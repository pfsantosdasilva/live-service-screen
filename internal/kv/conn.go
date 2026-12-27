package kv

import (
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/resp"
)

// How long, and how much, a connection closed for a protocol error is still
// read.
const (
	lingerTimeout = 500 * time.Millisecond
	lingerBytes   = 64 << 10
)

// conn is one client. One goroutine reads and runs its commands.
type conn struct {
	nc           net.Conn
	store        *Store
	idleTimeout  time.Duration
	writeTimeout time.Duration

	// writeMu guards w, so that other goroutines can push messages to the
	// connection.
	writeMu sync.Mutex
	w       *resp.Writer

	// stopMu orders stop against the renewal of the read deadline, which would
	// otherwise undo it.
	stopMu   sync.Mutex
	stopping bool
}

// serve runs commands until the client leaves, times out, breaks the protocol
// or the server stops.
func (c *conn) serve() error {
	r := resp.NewReader(c, resp.Limits{})
	for c.renewReadDeadline() {
		args, err := r.ReadCommand()
		if err != nil {
			var pe *resp.ProtocolError
			if errors.As(err, &pe) {
				c.refuse("ERR Protocol error: " + pe.Msg)
			}
			return err
		}
		if err := c.send(dispatch(c, args)); err != nil {
			return err
		}
	}
	return c.flush()
}

// Read is what the command reader reads from. It is called only when the
// buffered input is used up, so replies to pipelined commands leave together,
// and none is held back while waiting for the peer.
func (c *conn) Read(p []byte) (int, error) {
	if err := c.flush(); err != nil {
		return 0, err
	}
	return c.nc.Read(p)
}

// renewReadDeadline gives the next command, as a whole, idleTimeout to arrive,
// so a half-sent one times out too. It returns false once the server stops.
func (c *conn) renewReadDeadline() bool {
	c.stopMu.Lock()
	defer c.stopMu.Unlock()
	if c.stopping {
		return false
	}
	// An error means the connection is closed, which the next read reports.
	_ = c.nc.SetReadDeadline(time.Now().Add(c.idleTimeout))
	return true
}

// stop interrupts a waiting read but lets the command in progress finish.
func (c *conn) stop() {
	c.stopMu.Lock()
	defer c.stopMu.Unlock()
	c.stopping = true
	_ = c.nc.SetReadDeadline(time.Unix(1, 0))
}

// send buffers one reply. The deadline is set here too because a full buffer
// is written out at once.
func (c *conn) send(r reply) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := c.nc.SetWriteDeadline(time.Now().Add(c.writeTimeout)); err != nil {
		return err
	}
	r(c.w)
	return nil
}

func (c *conn) flush() error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := c.nc.SetWriteDeadline(time.Now().Add(c.writeTimeout)); err != nil {
		return err
	}
	return c.w.Flush()
}

// refuse sends a last error. Closing with unread input makes TCP reset the
// connection, which can destroy that reply, so some input is drained first.
func (c *conn) refuse(msg string) {
	if c.send(errorReply(msg)) != nil || c.flush() != nil {
		return
	}
	if tcp, ok := c.nc.(*net.TCPConn); ok {
		_ = tcp.CloseWrite()
		_ = tcp.SetReadDeadline(time.Now().Add(lingerTimeout))
		_, _ = io.CopyN(io.Discard, tcp, lingerBytes)
	}
}
