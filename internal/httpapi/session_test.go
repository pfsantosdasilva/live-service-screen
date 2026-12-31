package httpapi

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/auth"
	"github.com/pfsantosdasilva/live-service-screen/internal/store"
)

var testPassword = strings.Repeat("x", 12)

const loginBody = `{"name":"lider","password":"xxxxxxxxxxxx"}`

// sessionServer has the account lider with testPassword.
func sessionServer(t *testing.T, change func(*Deps)) (http.Handler, *bytes.Buffer) {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	service := auth.New(db, auth.Options{Params: auth.Params{Memory: 8, Time: 1, Threads: 1}})
	if err := service.SetPassword(context.Background(), "lider", testPassword); err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	d := Deps{Logger: slog.New(slog.NewJSONHandler(logs, nil)), Auth: service}
	if change != nil {
		change(&d)
	}
	return New(d), logs
}

type call struct {
	method, body, addr string
	header             map[string]string
	cookie             *http.Cookie
}

func do(h http.Handler, c call) *httptest.ResponseRecorder {
	var body io.Reader
	if c.body != "" {
		body = strings.NewReader(c.body)
	}
	req := httptest.NewRequestWithContext(context.Background(), c.method, "/v1/session", body)
	if c.method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range c.header {
		req.Header.Set(k, v)
	}
	if c.addr != "" {
		req.RemoteAddr = c.addr
	}
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	return res
}

func sessionCookie(t *testing.T, res *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	cookies := res.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies = %v", cookies)
	}
	return cookies[0]
}

func expect(t *testing.T, res *httptest.ResponseRecorder, status int, body string) {
	t.Helper()
	if res.Code != status || !strings.Contains(res.Body.String(), body) {
		t.Fatalf("got %d %s, want %d containing %s", res.Code, res.Body, status, body)
	}
	if got := res.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
}

func TestSessionFlow(t *testing.T) {
	h, logs := sessionServer(t, nil)

	res := do(h, call{method: "POST", body: loginBody})
	expect(t, res, 200, `{"name":"lider"}`)
	cookie := sessionCookie(t, res)

	expect(t, do(h, call{method: "GET", cookie: cookie}), 200, `{"name":"lider"}`)
	expect(t, do(h, call{method: "HEAD", cookie: cookie}), 200, "")

	res = do(h, call{method: "DELETE", cookie: cookie})
	expect(t, res, 204, "")
	if gone := sessionCookie(t, res); gone.Name != cookie.Name || gone.MaxAge >= 0 || !gone.Secure || gone.Path != "/" {
		t.Fatalf("clearing cookie = %v", gone)
	}
	expect(t, do(h, call{method: "GET", cookie: cookie}), 401, `"unauthorized"`)
	expect(t, do(h, call{method: "DELETE", cookie: cookie}), 401, `"unauthorized"`)

	for _, secret := range []string{testPassword, cookie.Value, "192.0.2.1"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatalf("log holds %q", secret)
		}
	}
}

func TestWithoutSession(t *testing.T) {
	h, _ := sessionServer(t, nil)
	forged := func(name, value string) *http.Cookie {
		return &http.Cookie{Name: name, Value: value, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode}
	}
	bad := []*http.Cookie{
		nil,
		forged("__Host-session", "short"),
		forged("__Host-session", strings.Repeat("x", 43)),
		forged("session", strings.Repeat("x", 43)),
	}
	for _, method := range []string{"GET", "HEAD", "DELETE"} {
		for _, c := range bad {
			expect(t, do(h, call{method: method, cookie: c}), 401, "")
		}
	}
	for _, method := range []string{"PUT", "PATCH", "OPTIONS"} {
		res := do(h, call{method: method})
		expect(t, res, 405, `"method_not_allowed"`)
		if got := res.Header().Get("Allow"); got != "GET, HEAD, POST, DELETE" {
			t.Fatalf("Allow = %q", got)
		}
	}
}

func TestCookieModes(t *testing.T) {
	tests := []struct {
		insecure bool
		name     string
	}{{false, "__Host-session"}, {true, "session"}}
	for _, tt := range tests {
		h, _ := sessionServer(t, func(d *Deps) { d.InsecureCookie = tt.insecure })
		c := sessionCookie(t, do(h, call{method: "POST", body: loginBody}))
		if c.Name != tt.name || c.Secure == tt.insecure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode ||
			c.Path != "/" || c.Domain != "" || c.MaxAge != 365*24*3600 {
			t.Errorf("insecure %v: cookie = %v", tt.insecure, c)
		}
		expect(t, do(h, call{method: "GET", cookie: c}), 200, "lider")
	}
}

// A browser forgets a cookie at its Max-Age, so a renewed session sends it again.
func TestCookieRenewal(t *testing.T) {
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Now()
	service := auth.New(db, auth.Options{
		Now: func() time.Time { return now }, Params: auth.Params{Memory: 8, Time: 1, Threads: 1},
	})
	if err := service.SetPassword(context.Background(), "lider", testPassword); err != nil {
		t.Fatal(err)
	}
	h := New(Deps{Logger: slog.New(slog.DiscardHandler), Auth: service})
	first := sessionCookie(t, do(h, call{method: "POST", body: loginBody}))

	if res := do(h, call{method: "GET", cookie: first}); len(res.Result().Cookies()) != 0 {
		t.Error("a new session sent its cookie again")
	}
	now = now.Add(48 * time.Hour)
	again := sessionCookie(t, do(h, call{method: "GET", cookie: first}))
	if again.Value != first.Value || again.MaxAge != first.MaxAge || !again.HttpOnly || !again.Secure ||
		again.SameSite != http.SameSiteStrictMode {
		t.Errorf("renewed cookie = %v", again)
	}
}

func TestLoginRequests(t *testing.T) {
	h, logs := sessionServer(t, nil)
	long := `{"name":"lider","password":"` + strings.Repeat("x", 5000) + `"}`
	tests := []struct {
		name, body, contentType string
		status                  int
		want                    string
	}{
		{name: "with charset", body: loginBody, contentType: "application/json; charset=utf-8", status: 200},
		{name: "trailing space", body: loginBody + "\n ", status: 200},
		{name: "form", body: loginBody, contentType: "application/x-www-form-urlencoded", status: 415},
		{name: "text", body: loginBody, contentType: "text/plain", status: 415},
		{name: "empty", status: 400},
		{name: "not JSON", body: "name=lider", status: 400},
		{name: "unknown field", body: `{"name":"lider","password":"x","admin":true}`, status: 400},
		{name: "second value", body: loginBody + "{}", status: 400},
		{name: "trailing text", body: loginBody + "x", status: 400},
		{name: "too large", body: long, status: 413},
		{name: "too large after the object", body: loginBody + strings.Repeat(" ", 5000), status: 413},
		{name: "wrong password", body: `{"name":"lider","password":"yyyyyyyyyyyy"}`, status: 401, want: "invalid_credentials"},
		{name: "unknown name", body: `{"name":"typed-secret","password":"xxxxxxxxxxxx"}`, status: 401, want: "invalid_credentials"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := call{method: "POST", body: tt.body}
			if tt.contentType != "" {
				c.header = map[string]string{"Content-Type": tt.contentType}
			}
			res := do(h, c)
			expect(t, res, tt.status, tt.want)
			if tt.status != 200 && len(res.Result().Cookies()) != 0 {
				t.Fatal("a refused login set a cookie")
			}
		})
	}
	if strings.Contains(logs.String(), "typed-secret") {
		t.Fatal("an unknown name was logged")
	}
}

func TestCrossOrigin(t *testing.T) {
	h, _ := sessionServer(t, nil)
	tests := []struct {
		name    string
		header  map[string]string
		refused bool
	}{
		{name: "no browser headers"},
		{name: "same origin", header: map[string]string{"Sec-Fetch-Site": "same-origin"}},
		{name: "typed by the user", header: map[string]string{"Sec-Fetch-Site": "none"}},
		{name: "cross site", header: map[string]string{"Sec-Fetch-Site": "cross-site"}, refused: true},
		{name: "another subdomain", header: map[string]string{"Sec-Fetch-Site": "same-site"}, refused: true},
		{name: "origin is the host", header: map[string]string{"Origin": "https://example.com"}},
		{name: "origin is another host", header: map[string]string{"Origin": "https://evil.example"}, refused: true},
		{name: "opaque origin", header: map[string]string{"Origin": "null"}, refused: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cookie := sessionCookie(t, do(h, call{method: "POST", body: loginBody}))
			post := do(h, call{method: "POST", body: loginBody, header: tt.header})
			del := do(h, call{method: "DELETE", cookie: cookie, header: tt.header})
			if !tt.refused {
				expect(t, post, 200, "")
				expect(t, del, 204, "")
				return
			}
			expect(t, post, 403, `"cross_origin"`)
			expect(t, del, 403, `"cross_origin"`)
			expect(t, do(h, call{method: "GET", cookie: cookie, header: tt.header}), 200, "")
		})
	}
}

func TestLoginLimitByAddress(t *testing.T) {
	const wrongBody = `{"name":"lider","password":"yyyyyyyyyyyy"}`
	cf := func(v string) map[string]string { return map[string]string{"CF-Connecting-IP": v} }
	tests := []struct {
		name          string
		trust         bool
		first, second call
		shared        bool // the second counts as the same client as the first
	}{
		{name: "other address", first: call{addr: "192.0.2.1:1"}, second: call{addr: "192.0.2.2:1"}},
		{name: "other port", first: call{addr: "192.0.2.1:1"}, second: call{addr: "192.0.2.1:2"}, shared: true},
		{name: "same IPv6 /64", first: call{addr: "[2001:db8::1]:1"}, second: call{addr: "[2001:db8::2]:1"}, shared: true},
		{name: "header not trusted", first: call{header: cf("192.0.2.7")}, second: call{header: cf("192.0.2.8")}, shared: true},
		{name: "trusted header", trust: true, first: call{header: cf("192.0.2.7")}, second: call{header: cf("192.0.2.8")}},
		{name: "bad header falls back", trust: true, first: call{header: cf("nonsense")}, second: call{}, shared: true},
		{
			name: "X-Forwarded-For ignored", trust: true, shared: true,
			first:  call{header: map[string]string{"X-Forwarded-For": "192.0.2.7"}},
			second: call{header: map[string]string{"X-Forwarded-For": "192.0.2.8"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, _ := sessionServer(t, func(d *Deps) { d.TrustCFConnectingIP = tt.trust })
			tt.first.method, tt.first.body = "POST", wrongBody
			tt.second.method, tt.second.body = "POST", loginBody
			for range 10 {
				expect(t, do(h, tt.first), 401, "")
			}
			res := do(h, tt.first)
			expect(t, res, 429, `"too_many_attempts"`)
			if got := res.Header().Get("Retry-After"); got != "900" && got != "899" {
				t.Fatalf("Retry-After = %q", got)
			}
			want := 200
			if tt.shared {
				want = 429
			}
			expect(t, do(h, tt.second), want, "")
		})
	}
}
