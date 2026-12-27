//nolint:bodyclose // every response is closed by a test cleanup
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/config"
)

// The whole server, with no key-value server to be found: it serves anyway,
// and stops at once although a screen is connected.
func TestRunWithoutKVEndsStreams(t *testing.T) {
	// A port that was just free and has nobody behind it.
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	nobody := ln.Addr().String()
	_ = ln.Close()

	// The address the server picked is read from its log.
	logs, w := io.Pipe()
	addr := make(chan string, 1)
	go func() {
		lines := json.NewDecoder(logs)
		for {
			var line struct{ Msg, Addr string }
			if lines.Decode(&line) != nil {
				return
			}
			if line.Msg == "server started" {
				addr <- line.Addr
			}
		}
	}()
	defer func() { _ = w.Close() }()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cfg := config.Config{Addr: "127.0.0.1:0", DBPath: filepath.Join(t.TempDir(), "live.db"), KVAddr: nobody}
	done := make(chan error, 1)
	go func() { done <- run(ctx, cfg, slog.New(slog.NewJSONHandler(w, nil))) }()

	var url string
	select {
	case a := <-addr:
		url = "http://" + a
	case err := <-done:
		t.Fatalf("run: %v", err)
	}
	get := func(path string) *http.Response {
		reqCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		t.Cleanup(stop)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = res.Body.Close() })
		return res
	}

	if res := get("/readyz"); res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("readyz = %d, want 503 without the key-value server", res.StatusCode)
	}
	stream := bufio.NewReader(get("/v1/live/stream").Body)
	for range 6 { // the retry hint and the first state
		if _, err := stream.ReadString('\n'); err != nil {
			t.Fatal(err)
		}
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("run did not stop")
	}
}
