package main

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/config"
)

func TestRunErrors(t *testing.T) {
	ln, err := new(net.ListenConfig).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	busy := ln.Addr().String()

	tests := []struct{ name, dbPath, want string }{
		{name: "database cannot open", dbPath: t.TempDir(), want: "opening database"},
		{name: "address in use", dbPath: filepath.Join(t.TempDir(), "live.db"), want: "listening on"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := run(context.Background(), config.Config{Addr: busy, DBPath: tt.dbPath}, slog.New(slog.DiscardHandler))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one with %q", err, tt.want)
			}
		})
	}
}

func TestHealthURL(t *testing.T) {
	tests := []struct{ addr, want string }{
		{":8086", "http://127.0.0.1:8086/healthz"},
		{"0.0.0.0:8086", "http://127.0.0.1:8086/healthz"},
		{"[::]:8086", "http://127.0.0.1:8086/healthz"},
		{"127.0.0.1:9000", "http://127.0.0.1:9000/healthz"},
		{"localhost:9000", "http://localhost:9000/healthz"},
	}
	for _, tt := range tests {
		got, err := healthURL(tt.addr)
		if err != nil || got != tt.want {
			t.Errorf("healthURL(%q) = %q, %v, want %q", tt.addr, got, err, tt.want)
		}
	}
}

func TestCheckHealth(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		down    bool
		wantErr bool
	}{
		{name: "healthy", status: http.StatusOK},
		{name: "unhealthy", status: http.StatusServiceUnavailable, wantErr: true},
		{name: "not running", status: http.StatusOK, down: true, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
			}))
			defer srv.Close()
			addr := srv.Listener.Addr().String()
			if tt.down {
				srv.Close()
			}
			if err := checkHealth(context.Background(), addr); (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, want error: %v", err, tt.wantErr)
			}
		})
	}
}

func TestServeShutdown(t *testing.T) {
	tests := []struct {
		name     string
		deadline time.Duration
		finishes bool
	}{
		{name: "in-flight request finishes", deadline: 2 * time.Second, finishes: true},
		{name: "deadline passes", deadline: 20 * time.Millisecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			started, release := make(chan struct{}), make(chan struct{})
			h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				close(started)
				<-release
				_, _ = io.WriteString(w, "done")
			})
			ln, err := new(net.ListenConfig).Listen(context.Background(), "tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			served := make(chan error, 1)
			go func() { served <- serve(ctx, newServer(h, slog.New(slog.DiscardHandler)), ln, tt.deadline) }()

			body := make(chan string, 1)
			go func() {
				req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+ln.Addr().String(), nil)
				res, err := http.DefaultClient.Do(req)
				if err != nil {
					body <- ""
					return
				}
				defer func() { _ = res.Body.Close() }()
				b, _ := io.ReadAll(res.Body)
				body <- string(b)
			}()

			<-started
			cancel()
			if tt.finishes {
				select {
				case err := <-served:
					t.Fatalf("serve returned before the request finished: %v", err)
				case <-time.After(50 * time.Millisecond):
				}
				close(release)
				if got := <-body; got != "done" {
					t.Fatalf("body = %q, want done", got)
				}
				if err := <-served; err != nil {
					t.Fatalf("serve: %v", err)
				}
				return
			}
			if err := <-served; err == nil {
				t.Fatal("serve = nil, want a deadline error")
			}
			close(release)
		})
	}
}

func TestParseMode(t *testing.T) {
	tests := []struct {
		args    []string
		want    mode
		wantErr bool
	}{
		{args: nil, want: modeServe},
		{args: []string{"-healthcheck"}, want: modeHealthcheck},
		{args: []string{"-backup"}, want: modeBackup},
		{args: []string{"-restore"}, want: modeRestore},
		{args: []string{"-backup=false", "-restore"}, want: modeRestore},
		{args: []string{"-backup", "-restore"}, wantErr: true},
		{args: []string{"-healthcheck", "-backup"}, wantErr: true},
		{args: []string{"-healthcheck", "-restore"}, wantErr: true},
		{args: []string{"-unknown"}, wantErr: true},
	}
	for _, tt := range tests {
		got, err := parseMode(tt.args, io.Discard)
		if (err != nil) != tt.wantErr || (err == nil && got != tt.want) {
			t.Errorf("parseMode(%q) = %v, %v, want %v, error: %v", tt.args, got, err, tt.want, tt.wantErr)
		}
	}
}
