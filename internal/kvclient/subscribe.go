package kvclient

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"sync"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/kv"
	"github.com/pfsantosdasilva/live-service-screen/internal/resp"
)

// Handler receives a subscription. Both functions are required. They run one at
// a time on the goroutine that called Subscribe, which reads nothing meanwhile:
// a handler that stays slow while messages keep coming makes the server drop the
// connection, and Established is then called again. Messages are never skipped
// within one connection, but are lost between two.
type Handler struct {
	// Established is called on the first subscription and after every
	// reconnect. Read the current state here.
	Established func()
	Message     func(channel string, payload []byte)
}

// Subscribe listens on the channels, reconnecting with backoff, until ctx is
// done. It returns ctx's error, or at once if the channels are not acceptable.
func (c *Client) Subscribe(ctx context.Context, h Handler, channels ...string) error {
	if len(channels) == 0 || len(channels) > kv.MaxChannels {
		return fmt.Errorf("kvclient: subscribe takes 1 to %d channels", kv.MaxChannels)
	}
	for _, name := range channels {
		if len(name) > kv.MaxChannelNameLen {
			return errors.New("kvclient: channel name too long")
		}
	}
	delay := c.opts.MinBackoff
	for ctx.Err() == nil {
		if c.session(ctx, h, channels) {
			delay = c.opts.MinBackoff
		}
		// Jitter, so that clients dropped together do not return together.
		select {
		case <-ctx.Done():
		case <-time.After(delay/2 + rand.N(delay/2+1)): //nolint:gosec // not for security
		}
		delay = min(2*delay, c.opts.MaxBackoff)
	}
	return ctx.Err()
}

// session runs one connection until it fails, and reports whether the
// subscription was established. Why it failed is of no use to the caller, who
// only has to read the state again once it is back.
func (c *Client) session(ctx context.Context, h Handler, channels []string) bool {
	dialCtx, cancel := context.WithTimeout(ctx, c.opts.Timeout)
	defer cancel()
	nc, err := new(net.Dialer).DialContext(dialCtx, "tcp", c.opts.Addr)
	if err != nil {
		return false
	}
	defer func() { _ = nc.Close() }()
	defer context.AfterFunc(ctx, func() { _ = nc.Close() })()

	w := resp.NewWriter(nc)
	write := func(args ...[]byte) error {
		if err := nc.SetWriteDeadline(time.Now().Add(c.opts.Timeout)); err != nil {
			return err
		}
		w.WriteCommand(args...)
		return w.Flush()
	}
	args := [][]byte{[]byte("SUBSCRIBE")}
	for _, name := range channels {
		args = append(args, []byte(name))
	}
	if write(args...) != nil {
		return false
	}

	r := resp.NewReader(nc, resp.Limits{})
	// The server confirms every channel before it sends any message.
	if nc.SetReadDeadline(time.Now().Add(c.opts.Timeout)) != nil {
		return false
	}
	for range channels {
		v, err := r.ReadReply()
		if err != nil || pushKind(v) != "subscribe" {
			return false
		}
	}

	done := make(chan struct{})
	var wg sync.WaitGroup
	defer wg.Wait()
	defer close(done)
	wg.Go(func() {
		ticker := time.NewTicker(c.opts.PingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				if write([]byte("PING")) != nil {
					_ = nc.Close()
					return
				}
			}
		}
	})

	if ctx.Err() == nil {
		h.Established()
	}
	for ctx.Err() == nil {
		// A pong is due every interval, so silence this long means the
		// connection is dead. Time spent in the handler does not count.
		if nc.SetReadDeadline(time.Now().Add(c.opts.PingInterval+c.opts.Timeout)) != nil {
			break
		}
		v, err := r.ReadReply()
		if err != nil {
			break
		}
		switch pushKind(v) {
		case "pong":
		case "message":
			if ctx.Err() == nil {
				h.Message(string(v.Array[1].Str), v.Array[2].Str)
			}
		default:
			return true
		}
	}
	return true
}

// pushKind returns the first element of a well-formed push, or "".
func pushKind(v resp.Value) string {
	if v.Kind != resp.Array || len(v.Array) < 2 {
		return ""
	}
	kind := string(v.Array[0].Str)
	if kind != "pong" && len(v.Array) != 3 {
		return ""
	}
	return kind
}
