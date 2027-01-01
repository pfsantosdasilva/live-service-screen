package main

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/auth"
	"github.com/pfsantosdasilva/live-service-screen/internal/config"
	"github.com/pfsantosdasilva/live-service-screen/internal/store"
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

func TestParseArgs(t *testing.T) {
	tests := []struct {
		args    []string
		want    command
		wantErr bool
	}{
		{args: nil, want: command{mode: modeServe}},
		{args: []string{"-healthcheck"}, want: command{mode: modeHealthcheck}},
		{args: []string{"-backup"}, want: command{mode: modeBackup}},
		{args: []string{"-restore"}, want: command{mode: modeRestore}},
		{args: []string{"-backup=false", "-restore"}, want: command{mode: modeRestore}},
		{args: []string{"-set-password", "lider"}, want: command{mode: modeSetPassword, account: "lider"}},
		{args: []string{"-set-password=reserva"}, want: command{mode: modeSetPassword, account: "reserva"}},
		{args: []string{"-backup", "-restore"}, wantErr: true},
		{args: []string{"-healthcheck", "-backup"}, wantErr: true},
		{args: []string{"-healthcheck", "-restore"}, wantErr: true},
		{args: []string{"-set-password", "lider", "-backup"}, wantErr: true},
		{args: []string{"-healthcheck", "-set-password", "lider"}, wantErr: true},
		{args: []string{"-restore", "-set-password", "lider"}, wantErr: true},
		{args: []string{"-set-password"}, wantErr: true},
		{args: []string{"-set-password", ""}, wantErr: true},
		{args: []string{"-set-password", "admin"}, wantErr: true},
		{args: []string{"-set-password", "lider", "typed-here"}, wantErr: true},
		{args: []string{"-unknown"}, wantErr: true},
	}
	for _, tt := range tests {
		var output strings.Builder
		got, err := parseArgs(tt.args, &output)
		if (err != nil) != tt.wantErr || (err == nil && got != tt.want) {
			t.Errorf("parseArgs(%q) = %v, %v, want %v, error: %v", tt.args, got, err, tt.want, tt.wantErr)
		}
		if strings.Contains(output.String(), "typed-here") {
			t.Errorf("parseArgs(%q) printed an argument: %s", tt.args, output.String())
		}
	}
}

func TestSetPassword(t *testing.T) {
	ctx := context.Background()
	cfg := config.Config{DBPath: filepath.Join(t.TempDir(), "live.db")}
	// The server has the database open meanwhile.
	db, err := store.Open(ctx, cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	password := strings.Repeat("x", 12)
	tests := []struct {
		name, input string
		ok          bool
	}{
		{name: "with newline", input: password + "\n", ok: true},
		{name: "with a Windows line end", input: "\ufeff" + password + "\r\n", ok: true},
		{name: "without newline", input: password, ok: true},
		{name: "longest", input: strings.Repeat("x", 128) + "\n", ok: true},
		{name: "empty", input: ""},
		{name: "too short", input: "x\n"},
		{name: "too long", input: strings.Repeat("x", 129)},
		{name: "far too long", input: strings.Repeat("x", 100_000)},
		{name: "two lines", input: password + "\n" + password + "\n"},
	}
	for _, tt := range tests {
		err := setPassword(ctx, cfg, "lider", strings.NewReader(tt.input))
		if (err == nil) != tt.ok {
			t.Errorf("%s: error = %v", tt.name, err)
		}
	}

	// Neither the line end nor what PowerShell adds is part of the password.
	service := auth.New(db, auth.Options{})
	if err := setPassword(ctx, cfg, "reserva", strings.NewReader("\ufeff"+password+"\r\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Login(ctx, netip.Addr{}, "reserva", password); err != nil {
		t.Fatal(err)
	}
}
