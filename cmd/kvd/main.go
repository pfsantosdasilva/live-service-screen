// Command kvd runs our own in-memory key-value server.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/config"
	"github.com/pfsantosdasilva/live-service-screen/internal/kv"
	"github.com/pfsantosdasilva/live-service-screen/internal/kvclient"
)

var version = "dev" // set at build time

const healthcheckTimeout = 2 * time.Second

func main() {
	healthcheck := flag.Bool("healthcheck", false, "check that the running server answers PING, then exit")
	flag.Parse()

	cfg, err := config.LoadKV(os.Getenv)
	if err != nil {
		slog.Error("invalid configuration", "error", err)
		os.Exit(1)
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))

	if *healthcheck {
		if err := checkHealth(context.Background(), cfg.Addr); err != nil {
			log.Error("healthcheck failed", "error", err)
			os.Exit(1)
		}
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, cfg, log); err != nil {
		log.Error("server stopped with an error", "error", err)
		stop()
		os.Exit(1)
	}
	log.Info("server stopped")
}

// run serves until ctx is done.
func run(ctx context.Context, cfg config.KV, log *slog.Logger) error {
	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", cfg.Addr, err)
	}
	log.Info("server started", "version", version, "addr", ln.Addr().String())
	return kv.NewServer(kv.NewStore(kv.StoreOptions{}), kv.ServerOptions{Logger: log}).Serve(ctx, ln)
}

// checkHealth is what the container healthcheck runs: the image has no shell.
// A wildcard listen address also dials the local host.
func checkHealth(ctx context.Context, addr string) error {
	client := kvclient.New(kvclient.Options{Addr: addr, Timeout: healthcheckTimeout})
	defer client.Close()
	return client.Ping(ctx)
}
