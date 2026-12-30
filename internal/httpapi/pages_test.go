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

	for _, tt := range []struct {
		path, contentType string
		page              bool
	}{
		{"/", html, true},
		{"/ao-vivo", html, true},
		{"/telao", html, true},
		{"/controle", html, true},
		{"/musicas", html, true},
		{"/cultos", html, true},
		{"/historico", html, true},
		{"/assets/historico.js", js, false},
		{"/assets/icon.png", "image/png", false},
		{"/assets/home.css", css, false},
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
	} {
		res := do(http.MethodGet, tt.path, "")
		if res.Code != 200 || res.Body.Len() == 0 || res.Header().Get("Content-Type") != tt.contentType ||
			res.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: %d %v", tt.path, res.Code, res.Header())
		}
		policy := res.Header().Get("Content-Security-Policy")
		if got := strings.Contains(policy, "script-src 'self'"); got != tt.page || strings.Contains(policy, "unsafe") ||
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
		"/nope", "/index.html", "/ao-vivo/", "/home.html", "/favicon.ico", "/telao/", "/follow.html", "/controle/", "/controle.html", "/musicas/", "/cultos/", "/historico/",
		"/login.html", "/assets/", "/assets/nope.js",
		"/assets/..%2ftelao.html", "/assets/%2e%2e%2fweb.go", "/assets/a/b",
	} {
		res := do(http.MethodGet, path, "")
		if res.Code != 404 || !strings.Contains(res.Body.String(), `"not_found"`) {
			t.Errorf("%s: %d %s", path, res.Code, res.Body)
		}
	}
	home := do(http.MethodGet, "/", "").Body.String()
	const download = `href="https://github.com/pfsantosdasilva/live-service-screen/releases/latest/download/culto.apk"` +
		` rel="noopener noreferrer"`
	for _, want := range []string{download, "Baixar o app Culto (Android)", `href="/ao-vivo"`} {
		if strings.Count(home, want) != 1 {
			t.Errorf("/: want %q once", want)
		}
	}
	// The app of the leader is not offered to members.
	if strings.Contains(strings.ToLower(home), "controle") || strings.Contains(home, "<script") {
		t.Errorf("/: %s", home)
	}
	if follow := do(http.MethodGet, "/ao-vivo", "").Body.String(); !strings.Contains(follow, "Aguardando o início do culto") {
		t.Errorf("/ao-vivo: %s", follow)
	}
	for _, path := range []string{"/", "/ao-vivo", "/telao", "/controle", "/musicas", "/cultos", "/historico"} {
		if body := do(http.MethodGet, path, "").Body.String(); !strings.Contains(body, `<link rel="icon" type="image/png" href="/assets/icon.png">`) {
			t.Errorf("%s: no favicon", path)
		}
	}
	for _, path := range []string{"/controle", "/musicas", "/cultos", "/historico"} {
		if body := do(http.MethodGet, path, "").Body.String(); strings.Count(body, `id="login-form"`) != 1 {
			t.Errorf("%s: no login form", path)
		}
	}
	// The router cleans the path first; what it points to does not exist.
	if res := do(http.MethodGet, "/assets/../web.go", ""); res.Code == 200 {
		t.Errorf("traversal: %d", res.Code)
	}
}
