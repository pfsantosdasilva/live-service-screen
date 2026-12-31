package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/pfsantosdasilva/live-service-screen/internal/control"
	"github.com/pfsantosdasilva/live-service-screen/internal/kvclient"
	"github.com/pfsantosdasilva/live-service-screen/internal/live"
)

// switchKV takes every write until it is switched off.
type switchKV struct{ down atomic.Bool }

func (k *switchKV) Set(context.Context, string, []byte) error {
	if k.down.Load() {
		return errors.New("dial 10.0.0.9: refused")
	}
	return nil
}

func (k *switchKV) Get(context.Context, string) ([]byte, bool, error)            { return nil, false, nil }
func (k *switchKV) Publish(context.Context, string, []byte) (int, error)         { return 0, nil }
func (k *switchKV) Subscribe(context.Context, kvclient.Handler, ...string) error { return nil }

var controlPosts = map[string]string{
	"/v1/control/next":     `{"version":0}`,
	"/v1/control/previous": `{"version":0}`,
	"/v1/control/goto":     `{"version":0,"item":"exemplo-leitura","slide":0}`,
	"/v1/control/blank":    `{"version":0,"blank":true}`,
}

// sampleOrder is a made-up order to move through.
type sampleOrder struct{}

func (sampleOrder) Current(context.Context) (control.Order, error) {
	return control.Order{Service: "exemplo", Items: []control.Item{
		{ID: "exemplo-musica", Title: "Música de exemplo", Slides: []control.Slide{
			{Text: "Primeira estrofe de exemplo", Label: "Estrofe 1"},
			{Text: "Refrão de exemplo", Label: "Refrão"},
		}},
		{ID: "exemplo-leitura", Title: "Leitura de exemplo", Slides: []control.Slide{{Text: "Texto de exemplo"}}},
		{ID: "exemplo-aviso", Title: "Aviso de exemplo", Slides: []control.Slide{{Text: "Aviso de exemplo"}}},
	}}, nil
}

type controlServer struct {
	http.Handler
	hub    *live.Hub
	kv     *switchKV
	cookie *http.Cookie
	logs   func() string
	deps   Deps // as the handler was built, where a test needs a variant
}

func newControlServer(t *testing.T) controlServer {
	t.Helper()
	store := &switchKV{}
	hub := live.NewHub(store, slog.New(slog.DiscardHandler))
	h, logs := sessionServer(t, func(d *Deps) { d.Control = control.New(hub, sampleOrder{}) })
	cookie := sessionCookie(t, do(h, call{method: "POST", body: loginBody}))
	return controlServer{Handler: h, hub: hub, kv: store, cookie: cookie, logs: logs.String}
}

func (s controlServer) send(method, path, body string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	if s.cookie != nil {
		req.AddCookie(s.cookie)
	}
	res := httptest.NewRecorder()
	s.ServeHTTP(res, req)
	return res
}

func (s controlServer) body(format string) string {
	return strings.Replace(format, "V", strconv.FormatInt(s.hub.Current().Version, 10), 1)
}

func TestControlFlow(t *testing.T) {
	s := newControlServer(t)
	res := s.send("GET", "/v1/control", "", nil)
	expect(t, res, 200, `"order":{"service":"exemplo","items":[{"id":"exemplo-musica"`)
	expect(t, res, 200, `"state":{`)

	expect(t, s.send("POST", "/v1/control/next", s.body(`{"version":V}`), nil), 200, `"item":"exemplo-musica","slide":0`)
	first := s.hub.Current().Version
	expect(t, s.send("POST", "/v1/control/goto", s.body(`{"version":V,"item":"exemplo-aviso","slide":0}`), nil),
		200, `"item":"exemplo-aviso"`)
	expect(t, s.send("POST", "/v1/control/blank", s.body(`{"version":V,"blank":true}`), nil), 200, `"blank":true`)
	expect(t, s.send("POST", "/v1/control/previous", s.body(`{"version":V}`), nil), 200, `"item":"exemplo-leitura"`)

	stale := s.send("POST", "/v1/control/next", `{"version":`+strconv.FormatInt(first, 10)+`}`, nil)
	expect(t, stale, 409, `"code":"stale_version"`)
	var got struct{ State live.State }
	if err := json.Unmarshal(stale.Body.Bytes(), &got); err != nil || got.State != s.hub.Current() {
		t.Fatalf("409 state = %+v, %v; want %+v", got.State, err, s.hub.Current())
	}
	expect(t, s.send("POST", "/v1/control/goto", s.body(`{"version":V,"item":"gone","slide":0}`), nil),
		422, `"slide_not_found"`)

	logs := s.logs()
	for _, want := range []string{`"account":"lider"`, `"action":"goto"`, `"action":"blank"`, `"item":"exemplo-aviso"`} {
		if !strings.Contains(logs, want) {
			t.Errorf("log lacks %s", want)
		}
	}
	if got := strings.Count(logs, `"screens changed"`); got != 4 {
		t.Errorf("%d changes logged, want 4", got)
	}
	if strings.Contains(logs, "café") || strings.Contains(logs, "leitura bíblica") {
		t.Error("slide text was logged")
	}
}

func TestControlRefused(t *testing.T) {
	s := newControlServer(t)
	anonymous := s
	anonymous.cookie = nil
	expect(t, anonymous.send("GET", "/v1/control", "", nil), 401, `"unauthorized"`)
	for path, body := range controlPosts {
		expect(t, anonymous.send("POST", path, body, nil), 401, `"unauthorized"`)
		expect(t, s.send("POST", path, body, map[string]string{"Sec-Fetch-Site": "cross-site"}), 403, `"cross_origin"`)
		expect(t, s.send("POST", path, body, map[string]string{"Content-Type": "text/plain"}), 415, "")
		res := s.send("GET", path, "", nil)
		expect(t, res, 405, "")
		if got := res.Header().Get("Allow"); got != "POST" {
			t.Errorf("%s: Allow = %q", path, got)
		}
	}
	res := s.send("POST", "/v1/control", "", nil)
	expect(t, res, 405, "")
	if got := res.Header().Get("Allow"); got != "GET, HEAD" {
		t.Errorf("Allow = %q", got)
	}
	if s.hub.Current().Version != 0 {
		t.Fatalf("a refused request changed the screens: %+v", s.hub.Current())
	}
}

func TestControlBadBodies(t *testing.T) {
	s := newControlServer(t)
	tests := map[string][]string{
		"next":     {``, `{}`, `{"version":null}`, `{"version":"0"}`, `{"version":0.5}`, `{"version":0,"x":1}`, `{"version":0}{}`},
		"previous": {`{}`, `[]`},
		"goto": {
			`{"item":"a","slide":0}`, `{"version":0,"slide":0}`, `{"version":0,"item":"a"}`,
			`{"version":0,"item":"a","slide":"0"}`,
		},
		"blank": {`{"version":0}`, `{"blank":true}`, `{"version":0,"blank":null}`, `{"version":0,"blank":1}`},
	}
	for action, bodies := range tests {
		for _, body := range bodies {
			expect(t, s.send("POST", "/v1/control/"+action, body, nil), 400, `"invalid_body"`)
		}
		expect(t, s.send("POST", "/v1/control/"+action, strings.Repeat(" ", 5000), nil), 413, `"body_too_large"`)
	}
	if s.hub.Current().Version != 0 {
		t.Fatalf("a bad body changed the screens: %+v", s.hub.Current())
	}
}

func TestControlUnavailable(t *testing.T) {
	s := newControlServer(t)
	s.kv.down.Store(true)
	for _, path := range []string{"/v1/control/next", "/v1/control/previous", "/v1/control/goto"} {
		res := s.send("POST", path, controlPosts[path], nil)
		expect(t, res, 503, `"code":"unavailable"`)
		if got := res.Header().Get("Retry-After"); got != "1" || strings.Contains(res.Body.String(), "refused") {
			t.Fatalf("Retry-After = %q, body %s", got, res.Body)
		}
	}
	if s.hub.Current().Version != 0 || !strings.Contains(s.logs(), "dial 10.0.0.9: refused") {
		t.Fatalf("state %+v, log %s", s.hub.Current(), s.logs())
	}
}
