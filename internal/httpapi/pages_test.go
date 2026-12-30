package httpapi

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPages(t *testing.T) {
	h := New(Deps{Logger: slog.New(slog.DiscardHandler)})
	do := func(method, path, etag string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), method, path, nil)
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	const html, js, css = "text/html; charset=utf-8", "text/javascript; charset=utf-8", "text/css; charset=utf-8"
	const manifest = "application/manifest+json"

	for _, tt := range []struct {
		path, contentType string
		page              bool
	}{
		{"/ao-vivo", html, true},
		{"/telao", html, true},
		{"/controle", html, true},
		{"/controle/musicas", html, true},
		{"/controle/cultos", html, true},
		{"/assets/app.js", js, false},
		{"/assets/musicas.js", js, false},
		{"/assets/cultos.js", js, false},
		{"/assets/editor.css", css, false},
		{"/assets/stream.js", js, false},
		{"/assets/follow.js", js, false},
		{"/assets/telao.js", js, false},
		{"/assets/controle.js", js, false},
		{"/assets/follow.css", css, false},
		{"/assets/telao.css", css, false},
		{"/assets/controle.css", css, false},
		{"/assets/controle.webmanifest", manifest, false},
		{"/assets/culto.webmanifest", manifest, false},
		{"/assets/controle-192.png", "image/png", false},
		{"/assets/culto-maskable.png", "image/png", false},
	} {
		res := do(http.MethodGet, tt.path, "")
		if res.Code != 200 || res.Body.Len() == 0 || res.Header().Get("Content-Type") != tt.contentType ||
			res.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: %d %v", tt.path, res.Code, res.Header())
		}
		policy := res.Header().Get("Content-Security-Policy")
		if got := strings.Contains(policy, "script-src 'self'"); got != tt.page ||
			strings.Contains(policy, "manifest-src 'self'") != tt.page || strings.Contains(policy, "unsafe") ||
			!strings.HasPrefix(policy, "default-src 'none'") {
			t.Errorf("%s: policy %q", tt.path, policy)
		}
		etag := res.Header().Get("ETag")
		if res := do(http.MethodGet, tt.path, etag); etag == "" || res.Code != 304 || res.Body.Len() != 0 {
			t.Errorf("%s with ETag %q: %d", tt.path, etag, res.Code)
		}
		if res := do(http.MethodPost, tt.path, ""); res.Code != 405 {
			t.Errorf("POST %s: %d", tt.path, res.Code)
		}
	}

	for _, path := range []string{
		"/nope", "/index.html", "/telao/", "/follow.html", "/controle/", "/controle.html", "/musicas/", "/cultos/",
		"/ao-vivo/", "/controle/musicas/", "/controle/cultos/",
		"/login.html", "/assets/", "/assets/nope.js",
		"/assets/..%2ftelao.html", "/assets/%2e%2e%2fweb.go", "/assets/a/b",
	} {
		res := do(http.MethodGet, path, "")
		if res.Code != 404 || !strings.Contains(res.Body.String(), `"not_found"`) {
			t.Errorf("%s: %d %s", path, res.Code, res.Body)
		}
	}
	for _, path := range []string{"/controle", "/controle/musicas", "/controle/cultos"} {
		if body := do(http.MethodGet, path, "").Body.String(); strings.Count(body, `id="login-form"`) != 1 {
			t.Errorf("%s: no login form", path)
		}
	}
	for from, to := range map[string]string{"/": "/ao-vivo", "/musicas": "/controle/musicas", "/cultos": "/controle/cultos"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			res := do(method, from, "")
			if res.Code != 302 || res.Header().Get("Location") != to || res.Header().Get("Cache-Control") != "no-cache" {
				t.Errorf("%s %s: %d %v", method, from, res.Code, res.Header())
			}
		}
		if res := do(http.MethodPost, from, ""); res.Code != 405 {
			t.Errorf("POST %s: %d", from, res.Code)
		}
	}
	// The router cleans the path first; what it points to does not exist.
	if res := do(http.MethodGet, "/assets/../web.go", ""); res.Code == 200 {
		t.Errorf("traversal: %d", res.Code)
	}
}
