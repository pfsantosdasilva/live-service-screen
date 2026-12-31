package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func passing(context.Context) error { return nil }

func TestRoutes(t *testing.T) {
	stuck := make(chan struct{})
	defer close(stuck)

	tests := []struct {
		name, method, path string
		check              func(context.Context) error
		status             int
		body               string
		wantLog            string
	}{
		{name: "health", path: "/healthz", status: 200, body: `{"status":"ok"}`},
		{
			name: "health ignores checks", path: "/healthz", status: 200, body: `{"status":"ok"}`,
			check: func(context.Context) error { return errors.New("down") },
		},
		{name: "ready without checks", path: "/readyz", status: 200, body: `{"status":"ok"}`},
		{name: "ready", path: "/readyz", check: passing, status: 200, body: `{"status":"ok"}`},
		{
			name: "failing check", path: "/readyz", status: 503, body: `"not_ready"`, wantLog: "secret detail",
			check: func(context.Context) error { return errors.New("secret detail") },
		},
		{
			name: "check ignores its timeout", path: "/readyz", status: 503, body: `"not_ready"`, wantLog: "did not finish",
			check: func(context.Context) error { <-stuck; return nil },
		},
		{
			name: "check panics", path: "/readyz", status: 503, body: `"not_ready"`, wantLog: "check panicked",
			check: func(context.Context) error { panic("boom") },
		},
		{name: "unknown path", path: "/nope", status: 404, body: `"code":"not_found"`},
		{name: "wrong method", method: "POST", path: "/healthz", status: 405, body: `"code":"method_not_allowed"`},
		{name: "wrong method on readyz", method: "DELETE", path: "/readyz", status: 405, body: `"method_not_allowed"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			d := Deps{Logger: slog.New(slog.NewJSONHandler(&logs, nil)), CheckTimeout: 20 * time.Millisecond}
			if tt.check != nil {
				d.Checks = []Check{{Name: "dep", Run: tt.check}}
			}
			req := httptest.NewRequestWithContext(context.Background(), tt.method, tt.path, nil)
			req.Header.Set("X-Request-ID", "from-client")
			res := httptest.NewRecorder()
			New(d).ServeHTTP(res, req)

			if res.Code != tt.status || !strings.Contains(res.Body.String(), tt.body) {
				t.Fatalf("got %d %s, want %d containing %s", res.Code, res.Body, tt.status, tt.body)
			}
			if strings.Contains(res.Body.String(), "secret detail") {
				t.Fatal("check error leaked into the response")
			}
			if !strings.Contains(logs.String(), tt.wantLog) {
				t.Fatalf("log %q does not contain %q", logs.String(), tt.wantLog)
			}
			if tt.status == 405 && res.Header().Get("Allow") != "GET, HEAD" {
				t.Fatalf("Allow = %q", res.Header().Get("Allow"))
			}
			if id := res.Header().Get("X-Request-ID"); id == "" || id == "from-client" {
				t.Fatalf("X-Request-ID = %q, want a generated one", id)
			}
			for _, h := range []string{"X-Content-Type-Options", "Referrer-Policy", "Content-Security-Policy"} {
				if res.Header().Get(h) == "" {
					t.Errorf("header %s is missing", h)
				}
			}
		})
	}
}

func TestProbesAreLoggedAtDebug(t *testing.T) {
	for path, logged := range map[string]bool{"/healthz": false, "/readyz": false, "/nope": true} {
		var logs bytes.Buffer
		h := New(Deps{Logger: slog.New(slog.NewJSONHandler(&logs, nil))})
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), "GET", path, nil))
		if got := strings.Contains(logs.String(), `"msg":"request"`); got != logged {
			t.Errorf("%s logged at info = %v, want %v", path, got, logged)
		}
	}
}

func TestPanicRecovery(t *testing.T) {
	var logs bytes.Buffer
	h := wrap(slog.New(slog.NewJSONHandler(&logs, nil)), false, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	}))
	res := httptest.NewRecorder()
	h.ServeHTTP(res, httptest.NewRequestWithContext(context.Background(), "GET", "/", nil))

	if res.Code != 500 || !strings.Contains(res.Body.String(), `"internal_error"`) || strings.Contains(res.Body.String(), "boom") {
		t.Fatalf("got %d %s", res.Code, res.Body)
	}
	for _, want := range []string{`"panic":"boom"`, `"status":500`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log does not contain %s: %s", want, logs.String())
		}
	}
}

// A real server, so the first line must arrive while the handler still runs.
func TestFlushThroughMiddleware(t *testing.T) {
	tests := []struct {
		name  string
		panic bool
	}{
		{name: "stream reaches the client"},
		{name: "panic after flush cuts the stream", panic: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			release := make(chan struct{})
			srv := httptest.NewServer(wrap(slog.New(slog.DiscardHandler), false, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, "first\n")
				if err := http.NewResponseController(w).Flush(); err != nil {
					t.Errorf("flush: %v", err)
				}
				select {
				case <-release:
				case <-r.Context().Done():
				}
				if tt.panic {
					panic("boom")
				}
			})))
			defer srv.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()

			body := bufio.NewReader(res.Body)
			if line, err := body.ReadString('\n'); err != nil || line != "first\n" {
				t.Fatalf("read %q, %v", line, err)
			}
			close(release)
			rest, err := io.ReadAll(body)
			if (err != nil) != tt.panic || len(rest) != 0 {
				t.Fatalf("rest = %q, error = %v", rest, err)
			}
		})
	}
}
