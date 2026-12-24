// Command server runs the live service screen.
package main

import (
	"log/slog"
	"os"

	"github.com/pfsantosdasilva/live-service-screen/internal/config"
)

var version = "dev" // set at build time

func main() {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		slog.Error("invalid configuration", "error", err)
		os.Exit(1)
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	log.Info("configuration loaded", "version", version, "addr", cfg.Addr)
}
