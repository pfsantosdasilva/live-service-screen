package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/config"
	"github.com/pfsantosdasilva/live-service-screen/internal/live"
)

// browser is a logged-in leader on one server.
type browser struct {
	t    *testing.T
	url  string
	http *http.Client
}

// ask sends a request and reads the answer into v, if there is one to read.
func (b browser) ask(method, path, body string, v any) int {
	b.t.Helper()
	req, err := http.NewRequestWithContext(b.t.Context(), method, b.url+path, strings.NewReader(body))
	if err != nil {
		b.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := b.http.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if v != nil {
		if err := json.NewDecoder(res.Body).Decode(v); err != nil {
			b.t.Fatal(err)
		}
	}
	return res.StatusCode
}

func (b browser) state() live.State {
	b.t.Helper()
	var answer struct{ State live.State }
	b.ask("GET", "/v1/control", "", &answer)
	return answer.State
}

func (b browser) next() live.State {
	b.t.Helper()
	var answer struct{ State live.State }
	body, _ := json.Marshal(map[string]int64{"version": b.state().Version})
	if code := b.ask("POST", "/v1/control/next", string(body), &answer); code != http.StatusOK {
		b.t.Fatalf("next = %d", code)
	}
	return answer.State
}

func (b browser) waitFor(text string) {
	b.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); b.state().Text != text; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			b.t.Fatalf("screen shows %q, want %q", b.state().Text, text)
		}
	}
}

// start runs a server with its own database until stop, and logs a leader in.
func start(t *testing.T, cfg config.Config) (b browser, stop func()) {
	t.Helper()
	password := strings.Repeat("x", 12)
	if err := setPassword(t.Context(), cfg, "lider", strings.NewReader(password)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- run(ctx, cfg, slog.New(slog.NewJSONHandler(io.Discard, nil))) }()
	stopped := false
	stop = func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("run: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("run did not stop")
		}
	}
	t.Cleanup(stop)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{DisableKeepAlives: true}
	b = browser{t: t, url: "http://" + cfg.Addr, http: &http.Client{Jar: jar, Transport: transport, Timeout: 5 * time.Second}}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		c, err := new(net.Dialer).DialContext(t.Context(), "tcp", cfg.Addr)
		if err == nil {
			_ = c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the server did not start")
		}
	}
	if code := b.ask("POST", "/v1/session", `{"name":"lider","password":"`+password+`"}`, nil); code != http.StatusOK {
		t.Fatalf("login = %d", code)
	}
	return b, stop
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

// shown counts the items with that title in the history of a server.
func (b browser) shown(title string) int {
	b.t.Helper()
	var answer struct {
		History []struct{ Items []struct{ Title string } }
	}
	if code := b.ask("GET", "/v1/history", "", &answer); code != http.StatusOK {
		b.t.Fatalf("history = %d", code)
	}
	n := 0
	for _, service := range answer.History {
		for _, item := range service.Items {
			if item.Title == title {
				n++
			}
		}
	}
	return n
}

func (b browser) goTo(item string, slide int) {
	b.t.Helper()
	body, _ := json.Marshal(map[string]any{"version": b.state().Version, "item": item, "slide": slide})
	if code := b.ask("POST", "/v1/control/goto", string(body), nil); code != http.StatusOK {
		b.t.Fatalf("goto = %d", code)
	}
}

// A church laptop copies an online server, goes on without it, follows it
// again when it is back, and sends it what was shown meanwhile.
func TestLocalModeEndToEnd(t *testing.T) {
	token := strings.Repeat("x", 32)
	historyInterval = 100 * time.Millisecond
	t.Cleanup(func() { historyInterval = 0 })
	kvAddr, stopKV, err := startKV(t.Context(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stopKV)
	onlineCfg := config.Config{Addr: freeAddr(t), DBPath: filepath.Join(t.TempDir(), "online.db"), KVAddr: kvAddr, SyncToken: token}
	online, stopOnline := start(t, onlineCfg)

	var song, service struct{ ID string }
	online.ask("POST", "/v1/songs", `{"title":"Exemplo","author":"Autoria inventada","source":"fonte inventada","public_domain":true,"lyrics":"um\n\ndois\n\ntrês\n\nquatro"}`, &song)
	online.ask("POST", "/v1/services", `{"title":"Culto","date":"2026-01-04"}`, &service)
	online.ask("PUT", "/v1/services/"+service.ID, `{"version":1,"title":"Culto","date":"2026-01-04","items":[{"song_id":"`+song.ID+`"},{"announcement":{"title":"Aviso","text":"recado"}}]}`, nil)
	online.ask("PUT", "/v1/services/current", `{"id":"`+service.ID+`"}`, nil)
	online.next()

	laptopCfg := config.Config{
		Addr: freeAddr(t), DBPath: filepath.Join(t.TempDir(), "laptop.db"),
		UpstreamURL: "http://" + onlineCfg.Addr, SyncToken: token,
	}
	laptop, stopLaptop := start(t, laptopCfg)
	laptop.waitFor("um")
	// The copy runs beside the mirror: wait for the order too.
	var view struct {
		Order struct {
			Service string
			Items   []struct{ ID string }
		}
	}
	for deadline := time.Now().Add(10 * time.Second); view.Order.Service != service.ID; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the library was not copied")
		}
		laptop.ask("GET", "/v1/control", "", &view)
	}
	if code := laptop.ask("GET", "/v1/sync/snapshot", "", nil); code != http.StatusNotFound {
		t.Fatalf("the laptop serves a snapshot: %d", code)
	}

	// What the mirror puts on the screen is the history of the online server.
	if n := laptop.shown("Exemplo"); n != 0 {
		t.Fatalf("the laptop recorded a mirrored slide %d times", n)
	}

	stopOnline()
	laptop.goTo(view.Order.Items[1].ID, 0) // only ever shown without internet
	laptop.goTo(view.Order.Items[0].ID, 0)
	if s := laptop.next(); s.Text != "dois" {
		t.Fatalf("without internet, next shows %q", s.Text)
	}
	if code := laptop.ask("GET", "/readyz", "", nil); code != http.StatusOK {
		t.Fatalf("readyz without the online server = %d", code)
	}

	// Back, with the same state as before: the slide chosen here stays. The
	// key-value server kept it, as the one beside a restarted server does.
	online, _ = start(t, onlineCfg)
	time.Sleep(2500 * time.Millisecond) // past the first retries of the mirror
	if got := laptop.state().Text; got != "dois" {
		t.Fatalf("the reconnect undid the slide chosen here: %q", got)
	}
	// What was shown offline arrives, and what the server had stays as it was.
	for deadline := time.Now().Add(10 * time.Second); online.shown("Aviso") == 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the history did not arrive")
		}
	}
	online.next()
	online.next()
	laptop.waitFor("três")

	// The laptop stops cleanly and, with no internet, starts from its copy.
	stopLaptop()
	laptopCfg.UpstreamURL = "http://" + freeAddr(t)
	laptop, stopLaptop = start(t, laptopCfg)
	if s := laptop.next(); s.Text != "um" {
		t.Fatalf("from the last copy, next shows %q", s.Text)
	}
	// A restart of the laptop sends nothing twice.
	stopLaptop()
	start(t, laptopCfg)
	for _, title := range []string{"Aviso", "Exemplo"} {
		if n := online.shown(title); n != 1 {
			t.Errorf("%q is %d times in the online history", title, n)
		}
	}
}
