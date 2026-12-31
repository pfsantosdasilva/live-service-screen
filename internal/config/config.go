// Package config reads the server settings from the environment.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// Config holds the validated server settings.
type Config struct {
	Addr     string
	LogLevel slog.Level
	DBPath   string // file of the SQLite database
	KVAddr   string // where to reach the key-value server

	CookieSecure        bool // false only for plain HTTP
	TrustCFConnectingIP bool // take the client address from CF-Connecting-IP

	// SyncToken is what a church laptop presents to copy the library: served
	// with it online, sent with it in local mode.
	SyncToken string
	// UpstreamURL is the online server to copy. Set, it means local mode.
	UpstreamURL string
	// The Cloudflare Access service token, if the upstream is behind Access.
	CFAccessClientID     string
	CFAccessClientSecret string
}

// MinSyncTokenLen is the shortest SYNC_TOKEN accepted, in bytes.
const MinSyncTokenLen = 32

// Load reads settings through getenv (os.Getenv in production). An unset value
// gets its default; an invalid one is an error, so the server never starts
// with a setting it silently ignored.
func Load(getenv func(string) string) (Config, error) {
	// Loopback by default: exposing the server is an explicit choice.
	cfg := Config{Addr: "127.0.0.1:8086", LogLevel: slog.LevelInfo, DBPath: "data/live.db", KVAddr: "127.0.0.1:6390", CookieSecure: true}

	if err := address(getenv, "HTTP_ADDR", &cfg.Addr); err != nil {
		return Config{}, err
	}
	if err := address(getenv, "KV_ADDR", &cfg.KVAddr); err != nil {
		return Config{}, err
	}
	if err := logLevel(getenv, &cfg.LogLevel); err != nil {
		return Config{}, err
	}
	if err := boolean(getenv, "COOKIE_SECURE", &cfg.CookieSecure); err != nil {
		return Config{}, err
	}
	if err := boolean(getenv, "TRUST_CF_CONNECTING_IP", &cfg.TrustCFConnectingIP); err != nil {
		return Config{}, err
	}
	if v := getenv("DB_PATH"); v != "" {
		// SQLite would read these as something other than a file on disk, and
		// a database in memory is lost on restart.
		if strings.TrimSpace(v) == "" || v == ":memory:" || strings.HasPrefix(v, "file:") || strings.HasSuffix(v, "/") {
			return Config{}, fmt.Errorf("DB_PATH: %q is not a file path", v)
		}
		cfg.DBPath = v
	}
	if err := upstreamSettings(getenv, &cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// upstreamSettings reads the settings of the copy between servers. No error
// repeats a value: they are secrets, or may hold one.
func upstreamSettings(getenv func(string) string, cfg *Config) error {
	for name, v := range map[string]*string{
		"SYNC_TOKEN":              &cfg.SyncToken,
		"CF_ACCESS_CLIENT_ID":     &cfg.CFAccessClientID,
		"CF_ACCESS_CLIENT_SECRET": &cfg.CFAccessClientSecret,
	} {
		*v = getenv(name)
		// They travel in HTTP headers.
		if strings.ContainsFunc(*v, func(r rune) bool { return r <= ' ' || r > '~' }) {
			return fmt.Errorf("%s: only printable ASCII with no spaces", name)
		}
	}
	if cfg.SyncToken != "" && len(cfg.SyncToken) < MinSyncTokenLen {
		return fmt.Errorf("SYNC_TOKEN: shorter than %d bytes", MinSyncTokenLen)
	}
	if (cfg.CFAccessClientID == "") != (cfg.CFAccessClientSecret == "") {
		return errors.New("CF_ACCESS_CLIENT_ID and CF_ACCESS_CLIENT_SECRET: set both or neither")
	}

	v := getenv("UPSTREAM_URL")
	if v == "" {
		return nil
	}
	u, err := url.Parse(v)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return errors.New("UPSTREAM_URL: want https://host, with no path, query or user")
	}
	ip := net.ParseIP(u.Hostname())
	loopback := u.Hostname() == "localhost" || (ip != nil && ip.IsLoopback())
	if u.Scheme != "https" && (u.Scheme != "http" || !loopback) {
		return errors.New("UPSTREAM_URL: must be https; plain http only for a loopback address")
	}
	if cfg.SyncToken == "" {
		return errors.New("SYNC_TOKEN: required with UPSTREAM_URL")
	}
	cfg.UpstreamURL = u.Scheme + "://" + u.Host
	return nil
}

// KV holds the validated settings of the key-value server.
type KV struct {
	Addr     string
	LogLevel slog.Level
}

// LoadKV reads the key-value server settings, with the rules of Load.
func LoadKV(getenv func(string) string) (KV, error) {
	// Loopback by default: the server has no authentication.
	cfg := KV{Addr: "127.0.0.1:6390", LogLevel: slog.LevelInfo}
	if err := address(getenv, "KV_ADDR", &cfg.Addr); err != nil {
		return KV{}, err
	}
	if err := logLevel(getenv, &cfg.LogLevel); err != nil {
		return KV{}, err
	}
	return cfg, nil
}

// address overwrites addr with the host:port in the variable name, if set.
func address(getenv func(string) string, name string, addr *string) error {
	v := getenv(name)
	if v == "" {
		return nil
	}
	_, port, err := net.SplitHostPort(v)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return fmt.Errorf("%s: port %q is not between 1 and 65535", name, port)
	}
	*addr = v
	return nil
}

// boolean overwrites b with the true or false in the variable name, if set.
func boolean(getenv func(string) string, name string, b *bool) error {
	v := getenv(name)
	if v == "" {
		return nil
	}
	parsed, err := strconv.ParseBool(v)
	if err != nil {
		return fmt.Errorf("%s: %q is not true or false", name, v)
	}
	*b = parsed
	return nil
}

func logLevel(getenv func(string) string, level *slog.Level) error {
	if v := getenv("LOG_LEVEL"); v != "" {
		if err := level.UnmarshalText([]byte(v)); err != nil {
			return fmt.Errorf("LOG_LEVEL: %w", err)
		}
	}
	return nil
}
