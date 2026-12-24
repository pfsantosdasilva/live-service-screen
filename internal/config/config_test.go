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
		{name: "defaults", want: Config{Addr: "127.0.0.1:8086", LogLevel: slog.LevelInfo}},
		{
			name: "all set",
			env:  map[string]string{"HTTP_ADDR": ":9000", "LOG_LEVEL": "debug"},
			want: Config{Addr: ":9000", LogLevel: slog.LevelDebug},
		},
		{name: "address without port", env: map[string]string{"HTTP_ADDR": "localhost"}, wantErr: "HTTP_ADDR"},
		{name: "port is not a number", env: map[string]string{"HTTP_ADDR": ":web"}, wantErr: "HTTP_ADDR"},
		{name: "port zero", env: map[string]string{"HTTP_ADDR": ":0"}, wantErr: "HTTP_ADDR"},
		{name: "port too large", env: map[string]string{"HTTP_ADDR": ":65536"}, wantErr: "HTTP_ADDR"},
		{name: "unknown log level", env: map[string]string{"LOG_LEVEL": "loud"}, wantErr: "LOG_LEVEL"},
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
