// Package kvclient talks to our key-value server.
package kvclient

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/resp"
)

// Default client settings.
const (
	DefaultTimeout      = 3 * time.Second
	DefaultPingInterval = 10 * time.Second
	DefaultMinBackoff   = 100 * time.Millisecond
	DefaultMaxBackoff   = 5 * time.Second
	// DefaultMaxIdle is well under the server's idle timeout, so that a
	// connection the server is about to drop is not used for a command.
	DefaultMaxIdle = time.Minute
)

// ErrClosed is returned by commands after Close.
var ErrClosed = errors.New("kvclient: closed")

// ServerError is an error reply.
type ServerError string

func (e ServerError) Error() string { return "kvclient: server: " + string(e) }

// Options configures a Client. A field other than Addr that is zero or negative
// takes its default.
type Options struct {
	Addr         string
	Timeout      time.Duration // per operation, dialing included
	PingInterval time.Duration
	MinBackoff   time.Duration
	MaxBackoff   time.Duration
	MaxIdle      time.Duration
}

// Client is safe for concurrent use. Commands share one connection and run one
// at a time; each Subscribe has its own.
//
// No command is retried: when one fails, the server may or may not have run it.
// The next command dials again.
type Client struct {
	opts   Options
	closed atomic.Bool
	lock   chan struct{} // guards the fields below; a channel, so waiting obeys ctx
	nc     net.Conn
	r      *resp.Reader
	w      *resp.Writer
	used   time.Time
}

// New returns a Client. It does not connect until it has to.
func New(o Options) *Client {
	set := func(v *time.Duration, def time.Duration) {
		if *v <= 0 {
			*v = def
		}
	}
	set(&o.Timeout, DefaultTimeout)
	set(&o.PingInterval, DefaultPingInterval)
	set(&o.MinBackoff, DefaultMinBackoff)
	set(&o.MaxBackoff, DefaultMaxBackoff)
	set(&o.MaxIdle, DefaultMaxIdle)
	return &Client{opts: o, lock: make(chan struct{}, 1)}
}

// Close closes the command connection, after the command in progress. A
// Subscribe ends with its context, not with Close.
func (c *Client) Close() {
	c.closed.Store(true)
	c.lock <- struct{}{}
	defer func() { <-c.lock }()
	c.discard()
}

// Ping reports whether the server answers.
func (c *Client) Ping(ctx context.Context) error {
	_, err := c.do(ctx, resp.SimpleString, []byte("PING"))
	return err
}

// Get returns the value of key and whether it exists.
func (c *Client) Get(ctx context.Context, key string) ([]byte, bool, error) {
	v, err := c.do(ctx, resp.BulkString, []byte("GET"), []byte(key))
	if err != nil || v.Kind == resp.Null {
		return nil, false, err
	}
	return v.Str, true, nil
}

// Set stores value under key.
func (c *Client) Set(ctx context.Context, key string, value []byte) error {
	_, err := c.do(ctx, resp.SimpleString, []byte("SET"), []byte(key), value)
	return err
}

// Del removes keys and returns how many existed.
func (c *Client) Del(ctx context.Context, keys ...string) (int, error) {
	args := [][]byte{[]byte("DEL")}
	for _, k := range keys {
		args = append(args, []byte(k))
	}
	v, err := c.do(ctx, resp.Integer, args...)
	return int(v.Int), err
}

// Expire makes key expire after seconds and reports whether it existed.
func (c *Client) Expire(ctx context.Context, key string, seconds int64) (bool, error) {
	v, err := c.do(ctx, resp.Integer, []byte("EXPIRE"), []byte(key), strconv.AppendInt(nil, seconds, 10))
	return v.Int == 1, err
}

// Publish sends payload to channel and returns how many subscribers it was
// queued for.
func (c *Client) Publish(ctx context.Context, channel string, payload []byte) (int, error) {
	v, err := c.do(ctx, resp.Integer, []byte("PUBLISH"), []byte(channel), payload)
	return int(v.Int), err
}

// do runs one command whose reply must be of the wanted kind, or null for a
// bulk string.
func (c *Client) do(ctx context.Context, want resp.Kind, args ...[]byte) (resp.Value, error) {
	ctx, cancel := context.WithTimeout(ctx, c.opts.Timeout)
	defer cancel()
	select {
	case c.lock <- struct{}{}:
		defer func() { <-c.lock }()
	case <-ctx.Done():
		return resp.Value{}, fmt.Errorf("kvclient: waiting for the connection: %w", ctx.Err())
	}
	if c.closed.Load() {
		return resp.Value{}, ErrClosed
	}

	v, err := c.roundTrip(ctx, args)
	switch {
	case err != nil:
		if ctx.Err() != nil {
			err = ctx.Err() // why the I/O was interrupted
		}
	case v.Kind == resp.Error:
		// The server closes after some errors, so none keeps the connection.
		err = ServerError(v.Str)
	case v.Kind != want && (want != resp.BulkString || v.Kind != resp.Null):
		err = errors.New("unexpected reply")
	default:
		c.used = time.Now()
		return v, nil
	}
	c.discard()
	return resp.Value{}, fmt.Errorf("kvclient: %s: %w", args[0], err)
}

func (c *Client) roundTrip(ctx context.Context, args [][]byte) (v resp.Value, err error) {
	if c.nc != nil && time.Since(c.used) > c.opts.MaxIdle {
		c.discard()
	}
	if c.nc == nil {
		nc, err := new(net.Dialer).DialContext(ctx, "tcp", c.opts.Addr)
		if err != nil {
			return v, err
		}
		c.nc, c.r, c.w = nc, resp.NewReader(nc, resp.Limits{}), resp.NewWriter(nc)
	}
	nc := c.nc
	// The context carries the timeout, so this covers both it and cancellation.
	if err := nc.SetDeadline(time.Time{}); err != nil {
		return v, err
	}
	stop := context.AfterFunc(ctx, func() { _ = nc.SetDeadline(time.Unix(1, 0)) })
	defer func() {
		// The interruption has started and could hit a later command.
		if !stop() {
			c.discard()
		}
	}()
	c.w.WriteCommand(args...)
	if err := c.w.Flush(); err != nil {
		return v, err
	}
	return c.r.ReadReply()
}

func (c *Client) discard() {
	if c.nc != nil {
		_ = c.nc.Close()
		c.nc, c.r, c.w = nil, nil, nil
	}
}
