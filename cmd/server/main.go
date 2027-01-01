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
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/auth"
	"github.com/pfsantosdasilva/live-service-screen/internal/config"
	"github.com/pfsantosdasilva/live-service-screen/internal/control"
	"github.com/pfsantosdasilva/live-service-screen/internal/history"
	"github.com/pfsantosdasilva/live-service-screen/internal/httpapi"
	"github.com/pfsantosdasilva/live-service-screen/internal/kv"
	"github.com/pfsantosdasilva/live-service-screen/internal/kvclient"
	"github.com/pfsantosdasilva/live-service-screen/internal/library"
	"github.com/pfsantosdasilva/live-service-screen/internal/live"
	"github.com/pfsantosdasilva/live-service-screen/internal/media"
	"github.com/pfsantosdasilva/live-service-screen/internal/store"
	"github.com/pfsantosdasilva/live-service-screen/internal/upstream"
	"github.com/pfsantosdasilva/live-service-screen/internal/worship"
)

var version = "dev" // set at build time

// How often a laptop looks for history to send; zero means the default. Only
// tests change it.
var historyInterval time.Duration

const (
	// Shorter than the 10 s Docker waits before killing a container.
	shutdownTimeout    = 8 * time.Second
	healthcheckTimeout = 2 * time.Second
	// What is left of the 10 s, to write the queued history.
	historyTimeout = time.Second
)

// What the program does, chosen by at most one flag.
type mode int

const (
	modeServe mode = iota
	modeHealthcheck
	modeBackup
	modeRestore
	modeSetPassword
)

type command struct {
	mode    mode
	account string // whose password -set-password changes
}

func parseArgs(args []string, output io.Writer) (command, error) {
	flags := flag.NewFlagSet("server", flag.ContinueOnError)
	flags.SetOutput(output)
	healthcheck := flags.Bool("healthcheck", false, "check that the running server answers /healthz, then exit")
	backup := flags.Bool("backup", false, "write a snapshot of the database to standard output, then exit")
	restore := flags.Bool("restore", false, "replace the database with a snapshot read from standard input, then exit")
	account := flags.String("set-password", "", "set the password of `account` (lider or reserva), read from standard input, then exit")
	if err := flags.Parse(args); err != nil {
		return command{}, err
	}
	setPassword := false
	flags.Visit(func(f *flag.Flag) { setPassword = setPassword || f.Name == "set-password" })

	chosen, count := modeServe, 0
	for m, set := range map[mode]bool{
		modeHealthcheck: *healthcheck, modeBackup: *backup, modeRestore: *restore, modeSetPassword: setPassword,
	} {
		if set {
			chosen, count = m, count+1
		}
	}
	// The messages do not repeat the arguments: someone may type a password there.
	var err error
	switch {
	case count > 1:
		err = errors.New("-healthcheck, -backup, -restore and -set-password cannot be combined")
	case setPassword && !auth.IsAccount(*account):
		err = errors.New("-set-password takes lider or reserva")
	case setPassword && flags.NArg() > 0:
		err = errors.New("-set-password takes only the account: the password is read from standard input")
	}
	if err != nil {
		_, _ = fmt.Fprintln(output, err)
		return command{}, err
	}
	return command{mode: chosen, account: *account}, nil
}

func main() {
	cmd, err := parseArgs(os.Args[1:], os.Stderr)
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
	if cmd.mode == modeBackup || cmd.mode == modeRestore || cmd.mode == modeSetPassword {
		logs = os.Stderr
	}
	log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: cfg.LogLevel}))

	switch cmd.mode {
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
	case modeSetPassword:
		// No signal handling, for the same reason.
		if err := setPassword(context.Background(), cfg, cmd.account, os.Stdin); err != nil {
			log.Error("setting the password failed", "account", cmd.account, "error", err)
			os.Exit(1)
		}
		log.Info("password set", "account", cmd.account)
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

// setPassword reads one line from r and sets it as the password of the account.
// It works while the server runs.
func setPassword(ctx context.Context, cfg config.Config, account string, r io.Reader) (err error) {
	// Enough to tell that a password is too long, with what Windows adds to it.
	data, err := io.ReadAll(io.LimitReader(r, auth.MaxPasswordLen+6))
	if err != nil {
		return fmt.Errorf("reading the password: %w", err)
	}
	// PowerShell may send a byte order mark first, and ends the line with "\r\n".
	password := strings.TrimPrefix(string(data), "\ufeff")
	password = strings.TrimSuffix(strings.TrimSuffix(password, "\n"), "\r")
	if strings.Contains(password, "\n") {
		return errors.New("the password must be one line")
	}
	db, err := store.Open(ctx, cfg.DBPath)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	return auth.New(db, auth.Options{}).SetPassword(ctx, account, password)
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

	// A church laptop runs one program: the key-value server is inside it, on a
	// port only it knows.
	local := cfg.UpstreamURL != ""
	kvAddr := cfg.KVAddr
	if local {
		addr, stopKV, err := startKV(ctx, log)
		if err != nil {
			return err
		}
		// Deferred before the client's, so it stops after the client is closed.
		defer stopKV()
		kvAddr = addr
	}

	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", cfg.Addr, err)
	}
	log.Info("server started", "version", version, "addr", ln.Addr().String())

	// Neither the client nor the hub needs the key-value server to be up: the
	// server starts without it and catches up when it appears.
	kv := kvclient.New(kvclient.Options{Addr: kvAddr})
	hub := live.NewHub(kv, log)
	hubCtx, stopHub := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { _ = hub.Run(hubCtx) }) // only ever returns the context's error
	defer func() {
		stopHub()
		wg.Wait()
		kv.Close()
	}()

	// Deferred after the database, so it writes before that closes.
	shown := history.New(ctx, db, log)
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), historyTimeout)
		defer cancel()
		err = errors.Join(err, shown.Close(closeCtx))
	}()

	photos, err := media.Open(filepath.Join(filepath.Dir(cfg.DBPath), "media"))
	if err != nil {
		return err
	}
	services := worship.New(db).WithPhotos(photos)
	// What a crash or a failed removal left behind.
	if err := services.SweepPhotos(ctx); err != nil {
		log.Warn("removing unused photos failed", "error", err)
	}
	deps := httpapi.Deps{
		Logger:  log,
		Checks:  []httpapi.Check{{Name: "database", Run: db.Ping}, {Name: "kv", Run: kv.Ping}},
		Live:    hub,
		Closing: ctx.Done(),

		Auth:                auth.New(db, auth.Options{}),
		InsecureCookie:      !cfg.CookieSecure,
		TrustCFConnectingIP: cfg.TrustCFConnectingIP,

		Control:  control.New(hub, services.Orders()).WithHistory(shown),
		Songs:    library.New(db),
		Services: services,
		Media:    photos,
		History:  shown,
	}
	if local {
		deps.ReadOnlyLibrary = true
		// Nothing waits for the online server: the last copy is served at once.
		syncCtx, stopSync := context.WithCancel(ctx)
		var syncing sync.WaitGroup
		client := upstream.New(upstream.Options{
			URL: cfg.UpstreamURL, Token: cfg.SyncToken,
			AccessClientID: cfg.CFAccessClientID, AccessClientSecret: cfg.CFAccessClientSecret,
			Copy: db, Screen: hub, History: db, Logger: log,
			HistoryInterval: historyInterval,
		})
		syncing.Go(func() { client.Run(syncCtx) })
		// Deferred last, so it stops before what it writes to.
		defer func() {
			stopSync()
			syncing.Wait()
		}()
	} else {
		deps.Replica, deps.SyncToken = db, cfg.SyncToken
	}
	h := httpapi.New(deps)
	return serve(ctx, newServer(h, log), limit(ln, maxConnections), shutdownTimeout)
}

// startKV serves the key-value store inside this process, on a loopback port
// picked by the system. It outlives ctx: stop ends it.
func startKV(ctx context.Context, log *slog.Logger) (addr string, stop func(), err error) {
	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, fmt.Errorf("starting the key-value server: %w", err)
	}
	server := kv.NewServer(kv.NewStore(kv.StoreOptions{}),
		kv.ServerOptions{Logger: log, ShutdownTimeout: time.Second})
	kvCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := server.Serve(kvCtx, ln); err != nil {
			log.Error("the key-value server stopped", "error", err)
		}
	}()
	return ln.Addr().String(), func() {
		cancel()
		<-done
	}, nil
}

func newServer(h http.Handler, log *slog.Logger) *http.Server {
	// No WriteTimeout on purpose: it would cut long-lived Server-Sent Events
	// streams. Handlers that need a write deadline set it per request.
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    maxHeaderBytes,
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
