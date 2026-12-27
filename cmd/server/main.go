// Command server runs the live service screen.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/config"
	"github.com/pfsantosdasilva/live-service-screen/internal/httpapi"
	"github.com/pfsantosdasilva/live-service-screen/internal/kvclient"
	"github.com/pfsantosdasilva/live-service-screen/internal/live"
	"github.com/pfsantosdasilva/live-service-screen/internal/store"
)

var version = "dev" // set at build time

const (
	// Shorter than the 10 s Docker waits before killing a container.
	shutdownTimeout    = 8 * time.Second
	healthcheckTimeout = 2 * time.Second
)

// What the program does, chosen by at most one flag.
type mode int

const (
	modeServe mode = iota
	modeHealthcheck
	modeBackup
	modeRestore
)

func parseMode(args []string, output io.Writer) (mode, error) {
	flags := flag.NewFlagSet("server", flag.ContinueOnError)
	flags.SetOutput(output)
	healthcheck := flags.Bool("healthcheck", false, "check that the running server answers /healthz, then exit")
	backup := flags.Bool("backup", false, "write a snapshot of the database to standard output, then exit")
	restore := flags.Bool("restore", false, "replace the database with a snapshot read from standard input, then exit")
	if err := flags.Parse(args); err != nil {
		return modeServe, err
	}
	chosen, count := modeServe, 0
	for m, set := range map[mode]bool{modeHealthcheck: *healthcheck, modeBackup: *backup, modeRestore: *restore} {
		if set {
			chosen, count = m, count+1
		}
	}
	if count > 1 {
		err := errors.New("-healthcheck, -backup and -restore cannot be combined")
		_, _ = fmt.Fprintln(output, err)
		return modeServe, err
	}
	return chosen, nil
}

func main() {
	chosen, err := parseMode(os.Args[1:], os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		os.Exit(2)
	}

	cfg, err := config.Load(os.Getenv)
	if err != nil {
		slog.Error("invalid configuration", "error", err)
		os.Exit(1)
	}
	// With -backup, standard output carries the snapshot and nothing else.
	logs := os.Stdout
	if chosen == modeBackup || chosen == modeRestore {
		logs = os.Stderr
	}
	log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: cfg.LogLevel}))

	switch chosen {
	case modeHealthcheck:
		if err := checkHealth(context.Background(), cfg.Addr); err != nil {
			log.Error("healthcheck failed", "error", err)
			os.Exit(1)
		}
		return
	case modeBackup:
		if err := backup(cfg, os.Stdout); err != nil {
			log.Error("backup failed", "error", err)
			os.Exit(1)
		}
		return
	case modeRestore:
		// No signal handling: a signal must stop a read that is waiting.
		previous, err := store.Restore(context.Background(), cfg.DBPath, os.Stdin)
		if err != nil {
			log.Error("restore failed", "error", err)
			os.Exit(1)
		}
		log.Info("database restored", "previous_database", previous)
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

// backup returns on a signal instead of dying, so that its temporary file is
// removed.
func backup(cfg config.Config, w io.Writer) error {
	// A reader that goes away must give a write error, not kill the process.
	signal.Ignore(syscall.SIGPIPE)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return store.Snapshot(ctx, cfg.DBPath, w)
}

// run serves until ctx is done. It returns instead of exiting, so that the
// database is closed on every path.
func run(ctx context.Context, cfg config.Config, log *slog.Logger) (err error) {
	db, err := store.Open(ctx, cfg.DBPath)
	if err != nil {
		return err
	}
	// Deferred, so it runs after the server has shut down.
	defer func() { err = errors.Join(err, db.Close()) }()

	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", cfg.Addr, err)
	}
	log.Info("server started", "version", version, "addr", ln.Addr().String())

	// Neither the client nor the hub needs the key-value server to be up: the
	// server starts without it and catches up when it appears.
	kv := kvclient.New(kvclient.Options{Addr: cfg.KVAddr})
	hub := live.NewHub(kv, log)
	hubCtx, stopHub := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { _ = hub.Run(hubCtx) }) // only ever returns the context's error
	defer func() {
		stopHub()
		wg.Wait()
		kv.Close()
	}()

	h := httpapi.New(httpapi.Deps{
		Logger:  log,
		Checks:  []httpapi.Check{{Name: "database", Run: db.Ping}, {Name: "kv", Run: kv.Ping}},
		Live:    hub,
		Closing: ctx.Done(),
	})
	return serve(ctx, newServer(h, log), ln, shutdownTimeout)
}

func newServer(h http.Handler, log *slog.Logger) *http.Server {
	// No WriteTimeout on purpose: it would cut long-lived Server-Sent Events
	// streams. Handlers that need a write deadline set it per request.
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
}

// serve runs srv on ln until ctx is done, then waits up to timeout for
// in-flight requests to finish.
func serve(ctx context.Context, srv *http.Server, ln net.Listener, timeout time.Duration) error {
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()

	select {
	case err := <-failed:
		return fmt.Errorf("serving: %w", err)
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return errors.Join(fmt.Errorf("shutting down: %w", err), srv.Close())
	}
	return nil
}

// healthURL turns a listen address into the local URL of /healthz.
func healthURL(addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("reading address: %w", err)
	}
	// A wildcard address says where to listen, not where to connect.
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/healthz", nil
}

// checkHealth is what the container healthcheck runs: the image has no curl.
func checkHealth(ctx context.Context, addr string) error {
	url, err := healthURL(addr)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, healthcheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("building request: %w", err)
	}
	// A zero Transport ignores HTTP_PROXY: this call never leaves the host.
	client := &http.Client{Transport: &http.Transport{}}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("calling %s: %w", url, err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %d", url, res.StatusCode)
	}
	return nil
}
