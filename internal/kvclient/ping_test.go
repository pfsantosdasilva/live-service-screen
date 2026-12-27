package kvclient

import (
	"context"
	"net"
	"testing"

	"github.com/pfsantosdasilva/live-service-screen/internal/kv"
)

func TestPing(t *testing.T) {
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- kv.NewServer(kv.NewStore(kv.StoreOptions{}), kv.ServerOptions{}).Serve(ctx, ln) }()

	c := New(Options{Addr: ln.Addr().String()})
	defer c.Close()
	if err := c.Ping(t.Context()); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := c.Ping(t.Context()); err == nil {
		t.Fatal("Ping succeeded without a server")
	}
}
