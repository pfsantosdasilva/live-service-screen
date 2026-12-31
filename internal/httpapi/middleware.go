package httpapi

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"
)

type requestIDKey struct{}

func requestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// wrap adds the request ID, access log, security headers and panic recovery.
// https says that the site is reached over HTTPS only.
func wrap(log *slog.Logger, https bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		// Always a new ID: a client value could forge or flood log lines.
		id := rand.Text()
		ctx := context.WithValue(r.Context(), requestIDKey{}, id)
		r = r.WithContext(ctx)

		h := w.Header()
		h.Set("X-Request-ID", id)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		if https {
			// For this host alone: other names of the domain are not ours to bind.
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}

		rec := &recorder{ResponseWriter: w}
		defer logRequest(ctx, log, rec, r, start)
		// Deferred last, so it runs before the access log and sets its status.
		defer recoverPanic(ctx, log, rec)
		next.ServeHTTP(rec, r)
	})
}

func logRequest(ctx context.Context, log *slog.Logger, rec *recorder, r *http.Request, start time.Time) {
	level := slog.LevelInfo
	if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
		level = slog.LevelDebug
	}
	status := rec.status
	if status == 0 {
		status = http.StatusOK
	}
	log.LogAttrs(ctx, level, "request",
		slog.String("request_id", requestID(ctx)), slog.String("method", r.Method),
		slog.String("path", r.URL.Path), slog.Int("status", status),
		slog.Duration("duration", time.Since(start)))
}

// recoverPanic must be deferred directly, or recover returns nil.
func recoverPanic(ctx context.Context, log *slog.Logger, rec *recorder) {
	v := recover()
	if v == nil {
		return
	}
	if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
		panic(v)
	}
	log.ErrorContext(ctx, "panic in handler",
		"request_id", requestID(ctx), "panic", v, "stack", string(debug.Stack()))
	if rec.status != 0 {
		// Part of the response is out: drop the connection so the client
		// does not take it as complete.
		panic(http.ErrAbortHandler)
	}
	writeError(rec, http.StatusInternalServerError, "internal_error", "Internal server error")
}

// recorder remembers the status sent; zero means nothing was sent yet.
type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(status int) {
	if r.status == 0 && status >= http.StatusOK {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

// FlushError is used by http.ResponseController. A flush sends the header.
func (r *recorder) FlushError() error {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return http.NewResponseController(r.ResponseWriter).Flush()
}

// Unwrap lets http.ResponseController reach the other optional methods.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
