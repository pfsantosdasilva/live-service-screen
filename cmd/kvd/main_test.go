package main

import (
	"context"
	"log/slog"
	"net"
	"testing"

	"github.com/pfsantosdasilva/live-service-screen/internal/config"
	"github.com/pfsantosdasilva/live-service-screen/internal/kv"
)

func TestRun(t *testing.T) {
	log := slog.New(slog.DiscardHandler)

	t.Run("stops with its context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		// Cancelled before listening, so either outcome is fine, but it returns.
		_ = run(ctx, config.KV{Addr: "127.0.0.1:0"}, log)
	})
	t.Run("address in use", func(t *testing.T) {
		ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ln.Close() }()
		if err := run(t.Context(), config.KV{Addr: ln.Addr().String()}, log); err == nil {
			t.Fatal("no error")
		}
	})
}

func TestCheckHealth(t *testing.T) {
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- kv.NewServer(kv.NewStore(kv.StoreOptions{}), kv.ServerOptions{}).Serve(ctx, ln) }()

	// The container checks the address it listens on, which may have no host.
	if err := checkHealth(t.Context(), ":"+port); err != nil {
		t.Fatalf("running server: %v", err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := checkHealth(t.Context(), ":"+port); err == nil {
		t.Fatal("stopped server passed")
	}
}
