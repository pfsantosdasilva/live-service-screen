// Package httpapi holds the HTTP routes and the middleware around them.
package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/control"
	"github.com/pfsantosdasilva/live-service-screen/internal/history"
	"github.com/pfsantosdasilva/live-service-screen/internal/library"
	"github.com/pfsantosdasilva/live-service-screen/internal/web"
	"github.com/pfsantosdasilva/live-service-screen/internal/worship"
)

// Check reports whether one dependency is ready. Run must honor ctx.
type Check struct {
	Name string
	Run  func(ctx context.Context) error
}

// Deps is what the handler needs.
type Deps struct {
	Logger       *slog.Logger
	Checks       []Check
	CheckTimeout time.Duration // per check; zero means one second

	// Live feeds /v1/live/stream; without it there is no such route.
	Live Live
	// Closing ends the streams when it is closed: http.Server.Shutdown waits
	// for them and they would never end on their own.
	Closing            <-chan struct{}
	MaxStreams         int           // zero means DefaultMaxStreams
	Heartbeat          time.Duration // zero means DefaultHeartbeat
	StreamWriteTimeout time.Duration // zero means DefaultStreamWriteTimeout

	// Auth serves /v1/session; without it there is no such route.
	Auth                Auth
	InsecureCookie      bool // for plain HTTP, as on a laptop with no certificate
	TrustCFConnectingIP bool // only if nothing but Cloudflare reaches the server

	// Control serves /v1/control; without it or Auth there is no such route.
	Control *control.Controller

	// Songs serves /v1/songs; without it or Auth there is no such route.
	Songs *library.Service

	// Services serves /v1/services; without it or Auth there is no such route.
	Services *worship.Planner

	// Media serves /v1/live/media, and with Services, Control and Auth
	// /v1/control/photos.
	Media Media

	// History serves /v1/history; without it or Auth there is no such route.
	History *history.Recorder

	// Replica and SyncToken serve the snapshot of the library, and History and
	// SyncToken take what a laptop showed; without both there is no such route.
	Replica   Replica
	SyncToken string

	// ReadOnlyLibrary refuses changes to songs and services, as on a church
	// laptop, where the next snapshot would replace them.
	ReadOnlyLibrary bool
}

// New returns the handler for the whole server.
func New(d Deps) http.Handler {
	if d.CheckTimeout == 0 {
		d.CheckTimeout = time.Second
	}
	if d.MaxStreams == 0 {
		d.MaxStreams = DefaultMaxStreams
	}
	if d.Heartbeat == 0 {
		d.Heartbeat = DefaultHeartbeat
	}
	if d.StreamWriteTimeout == 0 {
		d.StreamWriteTimeout = DefaultStreamWriteTimeout
	}
	mux := http.NewServeMux()
	get := func(path string, h http.HandlerFunc) {
		mux.HandleFunc("GET "+path, h)
		// Without a method this matches only what the line above does not.
		mux.HandleFunc(path, methodNotAllowed("GET, HEAD"))
	}
	get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	get("/readyz", d.ready)
	if d.Live != nil {
		get("/v1/live/stream", d.stream())
	}
	if d.Media != nil {
		d.mediaRoutes(mux)
	}
	if d.SyncToken != "" {
		d.syncRoutes(mux)
	}
	if d.Auth != nil {
		d.sessionRoutes(mux)
		if d.Control != nil {
			d.controlRoutes(mux)
		}
		if d.Songs != nil {
			d.songRoutes(mux)
		}
		if d.Services != nil {
			d.serviceRoutes(mux)
			if d.Media != nil {
				d.photoRoutes(mux)
			}
		}
		if d.History != nil {
			d.historyRoutes(mux)
		}
	}
	get("/{$}", web.Page("home.html"))
	get("/ao-vivo", web.Page("follow.html"))
	get("/telao", web.Page("telao.html"))
	get("/controle", web.Page("controle.html"))
	get("/musicas", web.Page("musicas.html"))
	get("/cultos", web.Page("cultos.html"))
	get("/historico", web.Page("historico.html"))
	get("/assets/{file}", web.Asset(notFound))
	mux.HandleFunc("/", notFound)
	return wrap(d.Logger, !d.InsecureCookie, mux)
}

func (d Deps) ready(w http.ResponseWriter, r *http.Request) {
	ok := true
	for _, c := range d.Checks {
		if err := runCheck(r.Context(), c, d.CheckTimeout); err != nil {
			ok = false
			d.Logger.WarnContext(r.Context(), "readiness check failed",
				"check", c.Name, "error", err, "request_id", requestID(r.Context()))
		}
	}
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "not_ready", "Service is not ready")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// runCheck stops waiting at the timeout even if the check ignores its context.
func runCheck(ctx context.Context, c Check, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		// The recovery middleware cannot catch a panic on this goroutine.
		defer func() {
			if v := recover(); v != nil {
				done <- fmt.Errorf("check panicked: %v", v)
			}
		}()
		done <- c.Run(ctx)
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return fmt.Errorf("check did not finish: %w", ctx.Err())
	}
}

// editsLibrary guards a route that changes songs or services. Choosing the
// current service is not one: it must work without internet.
func (d Deps) editsLibrary(next http.HandlerFunc) http.HandlerFunc {
	if !d.ReadOnlyLibrary {
		return next
	}
	return func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusConflict, "local_read_only",
			"Songs and services are changed on the online site, not on this computer")
	}
}

func notFound(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotFound, "not_found", "Resource not found")
}

func methodNotAllowed(allow string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Allow", allow)
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed")
	}
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// An error here means the client is gone; there is nobody left to tell.
	_ = json.NewEncoder(w).Encode(v)
}
