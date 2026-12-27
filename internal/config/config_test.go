package config

import (
	"log/slog"
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    Config
		wantErr string
	}{
		{name: "defaults", want: Config{Addr: "127.0.0.1:8086", LogLevel: slog.LevelInfo, DBPath: "data/live.db", KVAddr: "127.0.0.1:6390", CookieSecure: true}},
		{
			name: "all set",
			env:  map[string]string{"HTTP_ADDR": ":9000", "LOG_LEVEL": "debug", "DB_PATH": "/data/live.db", "KV_ADDR": "kv:6390", "COOKIE_SECURE": "false", "TRUST_CF_CONNECTING_IP": "true"},
			want: Config{Addr: ":9000", LogLevel: slog.LevelDebug, DBPath: "/data/live.db", KVAddr: "kv:6390", TrustCFConnectingIP: true},
		},
		{name: "cookie setting is not a boolean", env: map[string]string{"COOKIE_SECURE": "no"}, wantErr: "COOKIE_SECURE"},
		{name: "proxy setting is not a boolean", env: map[string]string{"TRUST_CF_CONNECTING_IP": "yes"}, wantErr: "TRUST_CF_CONNECTING_IP"},
		{name: "address without port", env: map[string]string{"HTTP_ADDR": "localhost"}, wantErr: "HTTP_ADDR"},
		{name: "port is not a number", env: map[string]string{"HTTP_ADDR": ":web"}, wantErr: "HTTP_ADDR"},
		{name: "port zero", env: map[string]string{"HTTP_ADDR": ":0"}, wantErr: "HTTP_ADDR"},
		{name: "port too large", env: map[string]string{"HTTP_ADDR": ":65536"}, wantErr: "HTTP_ADDR"},
		{name: "unknown log level", env: map[string]string{"LOG_LEVEL": "loud"}, wantErr: "LOG_LEVEL"},
		{name: "key-value address without port", env: map[string]string{"KV_ADDR": "kv"}, wantErr: "KV_ADDR"},
		{name: "database in memory", env: map[string]string{"DB_PATH": ":memory:"}, wantErr: "DB_PATH"},
		{name: "database as URI", env: map[string]string{"DB_PATH": "file:live.db"}, wantErr: "DB_PATH"},
		{name: "database is a directory name", env: map[string]string{"DB_PATH": "data/"}, wantErr: "DB_PATH"},
		{name: "database path is blank", env: map[string]string{"DB_PATH": "  "}, wantErr: "DB_PATH"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Load(func(k string) string { return tt.env[k] })
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want one naming %s", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestLoadKV(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    KV
		wantErr string
	}{
		{name: "defaults", want: KV{Addr: "127.0.0.1:6390", LogLevel: slog.LevelInfo}},
		{
			name: "all set",
			env:  map[string]string{"KV_ADDR": "127.0.0.1:7000", "LOG_LEVEL": "warn"},
			want: KV{Addr: "127.0.0.1:7000", LogLevel: slog.LevelWarn},
		},
		{name: "address without port", env: map[string]string{"KV_ADDR": "localhost"}, wantErr: "KV_ADDR"},
		{name: "port zero", env: map[string]string{"KV_ADDR": ":0"}, wantErr: "KV_ADDR"},
		{name: "unknown log level", env: map[string]string{"LOG_LEVEL": "loud"}, wantErr: "LOG_LEVEL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := LoadKV(func(k string) string { return tt.env[k] })
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want one naming %s", err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("got %+v, %v; want %+v", got, err, tt.want)
			}
		})
	}
}
