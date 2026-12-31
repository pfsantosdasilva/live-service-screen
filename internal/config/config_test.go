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

func TestLoadUpstream(t *testing.T) {
	token := strings.Repeat("x", 32)
	local := func(url string) map[string]string {
		return map[string]string{"UPSTREAM_URL": url, "SYNC_TOKEN": token}
	}
	tests := []struct {
		name    string
		env     map[string]string
		wantURL string
		wantErr string
	}{
		{name: "normal mode without a token"},
		{name: "token online", env: map[string]string{"SYNC_TOKEN": token}},
		{name: "local mode", env: local("https://culto.example.org"), wantURL: "https://culto.example.org"},
		{name: "trailing slash", env: local("https://culto.example.org/"), wantURL: "https://culto.example.org"},
		{name: "http on localhost", env: local("http://localhost:8086"), wantURL: "http://localhost:8086"},
		{name: "http on a loopback address", env: local("http://127.0.0.1:8086"), wantURL: "http://127.0.0.1:8086"},
		{name: "http on IPv6 loopback", env: local("http://[::1]:8086"), wantURL: "http://[::1]:8086"},
		{name: "http elsewhere", env: local("http://culto.example.org"), wantErr: "UPSTREAM_URL"},
		{name: "http on the network", env: local("http://192.168.0.2"), wantErr: "UPSTREAM_URL"},
		{name: "another scheme", env: local("ftp://localhost"), wantErr: "UPSTREAM_URL"},
		{name: "no scheme", env: local("culto.example.org"), wantErr: "UPSTREAM_URL"},
		{name: "path", env: local("https://culto.example.org/v1"), wantErr: "UPSTREAM_URL"},
		{name: "query", env: local("https://culto.example.org?a=1"), wantErr: "UPSTREAM_URL"},
		{name: "user", env: local("https://someone@culto.example.org"), wantErr: "UPSTREAM_URL"},
		{name: "no token", env: map[string]string{"UPSTREAM_URL": "https://culto.example.org"}, wantErr: "SYNC_TOKEN"},
		{name: "short token", env: map[string]string{"SYNC_TOKEN": token[1:]}, wantErr: "SYNC_TOKEN"},
		{name: "token with a space", env: map[string]string{"SYNC_TOKEN": token + " y"}, wantErr: "SYNC_TOKEN"},
		{name: "half an Access token", env: map[string]string{"CF_ACCESS_CLIENT_ID": "test-id"}, wantErr: "CF_ACCESS"},
		{name: "other half", env: map[string]string{"CF_ACCESS_CLIENT_SECRET": "test-value"}, wantErr: "CF_ACCESS"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Load(func(k string) string { return tt.env[k] })
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want one naming %s", err, tt.wantErr)
				}
				for _, v := range tt.env {
					if strings.Contains(err.Error(), v) {
						t.Fatalf("the error repeats a value: %v", err)
					}
				}
				return
			}
			if err != nil || got.UpstreamURL != tt.wantURL || got.SyncToken != tt.env["SYNC_TOKEN"] {
				t.Fatalf("got %+v, %v", got, err)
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
