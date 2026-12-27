package kv

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/resp"
)

// Default server settings.
const (
	DefaultMaxConns     = 256
	DefaultIdleTimeout  = 5 * time.Minute
	DefaultWriteTimeout = 5 * time.Second
	// DefaultShutdownTimeout is longer than the write timeout, so that a stalled
	// client is normally dropped before force is needed.
	DefaultShutdownTimeout = 8 * time.Second
	defaultSweepInterval   = 100 * time.Millisecond

	sweepBatch    = 100 // entries removed per lock of the store
	rejectTimeout = 100 * time.Millisecond

	minAcceptDelay = 5 * time.Millisecond
	maxAcceptDelay = time.Second
)

// ErrForcedShutdown means some connections did not finish in time and were cut.
var ErrForcedShutdown = errors.New("kv: connections closed by force")

// ServerOptions configures a Server. A field that is zero or negative takes its
// default.
type ServerOptions struct {
	MaxConns        int
	IdleTimeout     time.Duration
	WriteTimeout    time.Duration
	ShutdownTimeout time.Duration
	SweepInterval   time.Duration
	// QueueLen and QueueBytes bound what waits to be sent to one subscriber.
	QueueLen   int
	QueueBytes int
	Logger     *slog.Logger
}

// Server serves a Store over TCP.
type Server struct {
	store *Store
	hub   *hub
	opts  ServerOptions

	mu    sync.Mutex
	conns map[*conn]struct{}
	wg    sync.WaitGroup
}

// NewServer returns a Server on store.
func NewServer(store *Store, o ServerOptions) *Server {
	if o.MaxConns <= 0 {
		o.MaxConns = DefaultMaxConns
	}
	if o.IdleTimeout <= 0 {
		o.IdleTimeout = DefaultIdleTimeout
	}
	if o.WriteTimeout <= 0 {
		o.WriteTimeout = DefaultWriteTimeout
	}
	if o.ShutdownTimeout <= 0 {
		o.ShutdownTimeout = DefaultShutdownTimeout
	}
	if o.SweepInterval <= 0 {
		o.SweepInterval = defaultSweepInterval
	}
	if o.QueueLen <= 0 {
		o.QueueLen = DefaultQueueLen
	}
	if o.QueueBytes <= 0 {
		o.QueueBytes = DefaultQueueBytes
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	return &Server{store: store, hub: newHub(), opts: o, conns: map[*conn]struct{}{}}
}

// Serve accepts connections on ln until ctx is done, then closes ln and every
// connection and waits for them. It must be called only once.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	sweepCtx, stopSweep := context.WithCancel(ctx)
	swept := make(chan struct{})
	go func() {
		defer close(swept)
		s.sweep(sweepCtx)
	}()
	stopClose := context.AfterFunc(ctx, func() { _ = ln.Close() })

	err := s.accept(ctx, ln)

	stopClose()
	_ = ln.Close()
	stopSweep()
	<-swept
	return errors.Join(err, s.shutdown())
}

// accept returns nil when ctx ends. Other errors are retried with a growing
// pause (running out of file descriptors passes), except a closed listener.
func (s *Server) accept(ctx context.Context, ln net.Listener) error {
	var delay time.Duration
	for {
		nc, err := ln.Accept()
		switch {
		case ctx.Err() != nil:
			if err == nil {
				_ = nc.Close()
			}
			return nil
		case errors.Is(err, net.ErrClosed):
			return fmt.Errorf("kv: accepting: %w", err)
		case err != nil:
			delay = min(max(2*delay, minAcceptDelay), maxAcceptDelay)
			s.opts.Logger.Warn("accept failed", "error", err, "retry_in", delay)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(delay):
			}
		default:
			delay = 0
			s.start(nc)
		}
	}
}

func (s *Server) start(nc net.Conn) {
	c := &conn{
		nc:           nc,
		store:        s.store,
		hub:          s.hub,
		queueLen:     s.opts.QueueLen,
		queueBytes:   s.opts.QueueBytes,
		idleTimeout:  s.opts.IdleTimeout,
		writeTimeout: s.opts.WriteTimeout,
		w:            resp.NewWriter(nc),
	}
	s.mu.Lock()
	full := len(s.conns) >= s.opts.MaxConns
	if !full {
		s.conns[c] = struct{}{}
	}
	s.mu.Unlock()
	if full {
		reject(nc)
		return
	}
	s.wg.Go(func() {
		defer func() {
			_ = nc.Close()
			s.mu.Lock()
			delete(s.conns, c)
			s.mu.Unlock()
		}()
		if err := c.serve(); err != nil && !errors.Is(err, io.EOF) {
			s.opts.Logger.Debug("connection closed", "error", err)
		}
	})
}

// reject runs on the accept loop: a few bytes always fit the empty send buffer
// of a new connection, so it does not wait for the peer.
func reject(nc net.Conn) {
	defer func() { _ = nc.Close() }()
	if err := nc.SetWriteDeadline(time.Now().Add(rejectTimeout)); err != nil {
		return
	}
	w := resp.NewWriter(nc)
	w.WriteError("ERR max number of clients reached")
	_ = w.Flush()
}

func (s *Server) shutdown() error {
	s.eachConn((*conn).stop)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.wg.Wait()
	}()
	select {
	case <-done:
		return nil
	case <-time.After(s.opts.ShutdownTimeout):
	}
	// Closing unblocks any read or write, so the wait below ends.
	s.eachConn(func(c *conn) { _ = c.nc.Close() })
	<-done
	return ErrForcedShutdown
}

func (s *Server) eachConn(f func(*conn)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.conns {
		f(c)
	}
}

func (s *Server) sweep(ctx context.Context) {
	ticker := time.NewTicker(s.opts.SweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// In batches, so that commands get the lock in between.
			for full := true; full && ctx.Err() == nil; {
				full = s.store.Sweep(sweepBatch) == sweepBatch
			}
		}
	}
}
