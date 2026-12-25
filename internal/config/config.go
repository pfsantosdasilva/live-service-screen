// Package config reads the server settings from the environment.
package config

import (
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
)

// Config holds the validated server settings.
type Config struct {
	Addr     string
	LogLevel slog.Level
	DBPath   string // file of the SQLite database
}

// Load reads settings through getenv (os.Getenv in production). An unset value
// gets its default; an invalid one is an error, so the server never starts
// with a setting it silently ignored.
func Load(getenv func(string) string) (Config, error) {
	// Loopback by default: exposing the server is an explicit choice.
	cfg := Config{Addr: "127.0.0.1:8086", LogLevel: slog.LevelInfo, DBPath: "data/live.db"}

	if v := getenv("HTTP_ADDR"); v != "" {
		_, port, err := net.SplitHostPort(v)
		if err != nil {
			return Config{}, fmt.Errorf("HTTP_ADDR: %w", err)
		}
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return Config{}, fmt.Errorf("HTTP_ADDR: port %q is not between 1 and 65535", port)
		}
		cfg.Addr = v
	}
	if v := getenv("LOG_LEVEL"); v != "" {
		if err := cfg.LogLevel.UnmarshalText([]byte(v)); err != nil {
			return Config{}, fmt.Errorf("LOG_LEVEL: %w", err)
		}
	}
	if v := getenv("DB_PATH"); v != "" {
		// SQLite would read these as something other than a file on disk, and
		// a database in memory is lost on restart.
		if strings.TrimSpace(v) == "" || v == ":memory:" || strings.HasPrefix(v, "file:") || strings.HasSuffix(v, "/") {
			return Config{}, fmt.Errorf("DB_PATH: %q is not a file path", v)
		}
		cfg.DBPath = v
	}
	return cfg, nil
}
