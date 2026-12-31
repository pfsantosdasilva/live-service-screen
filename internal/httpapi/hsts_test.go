package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStrictTransportSecurity(t *testing.T) {
	for insecure, want := range map[bool]string{false: "max-age=31536000", true: ""} {
		h := New(Deps{Logger: slog.New(slog.DiscardHandler), InsecureCookie: insecure})
		for _, path := range []string{"/", "/assets/stream.js", "/healthz", "/nope"} {
			res := httptest.NewRecorder()
			h.ServeHTTP(res, httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil))
			if got := res.Header().Get("Strict-Transport-Security"); got != want {
				t.Errorf("insecure=%v %s: %q, want %q", insecure, path, got, want)
			}
		}
	}
}
