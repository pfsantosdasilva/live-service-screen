package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pfsantosdasilva/live-service-screen/internal/control"
	"github.com/pfsantosdasilva/live-service-screen/internal/history"
	"github.com/pfsantosdasilva/live-service-screen/internal/library"
	"github.com/pfsantosdasilva/live-service-screen/internal/live"
	"github.com/pfsantosdasilva/live-service-screen/internal/store"
	"github.com/pfsantosdasilva/live-service-screen/internal/worship"
)

// newHistoryServer also gives the recorder, to be closed before reading what
// it wrote. wrap, if given, stands between it and the database.
func newHistoryServer(t *testing.T, wrap ...func(history.Store) history.Store) (controlServer, *history.Recorder) {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var kept history.Store = db
	for _, w := range wrap {
		kept = w(kept)
	}
	shown := history.New(t.Context(), kept, slog.New(slog.DiscardHandler))
	t.Cleanup(func() { _ = shown.Close(context.Background()) })
	hub := live.NewHub(&switchKV{}, slog.New(slog.DiscardHandler))
	planner := worship.New(db)
	h, logs := sessionServer(t, func(d *Deps) {
		d.Songs, d.Services, d.History = library.New(db), planner, shown
		d.Control = control.New(hub, planner.Orders()).WithHistory(shown)
	})
	cookie := sessionCookie(t, do(h, call{method: "POST", body: loginBody}))
	return controlServer{Handler: h, hub: hub, cookie: cookie, logs: logs.String}, shown
}

func TestHistoryOfAService(t *testing.T) {
	s, shown := newHistoryServer(t)
	song := s.song(t, "A inventada", "segredo um\n\nsegredo dois")
	id := s.service(t)
	s.put(t, id, 1, song, "@Sl 23", "!Ensaio|texto do aviso")
	s.send("PUT", "/v1/services/current", `{"id":"`+id+`"}`, nil)
	expect(t, s.send("GET", "/v1/history", "", nil), 200, `{"history":[],"more":false}`)
	// The song twice, the passage six times, the announcement, and back.
	for range 9 {
		s.move(t, "next")
	}
	s.move(t, "previous")
	if err := shown.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Deleting what was shown does not delete the record.
	if res := s.send("DELETE", "/v1/services/"+id, "", nil); res.Code != 204 {
		t.Fatalf("DELETE = %d", res.Code)
	}
	if res := s.send("DELETE", "/v1/songs/"+song, "", nil); res.Code != 204 {
		t.Fatalf("DELETE song = %d", res.Code)
	}
	res := s.send("GET", "/v1/history?limit=1", "", nil)
	expect(t, res, 200, `"service_id":"`+id+`","title":"Culto","date":"2026-01-04"`)
	if got := res.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
	var got struct{ History []history.Service }
	if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil || len(got.History) != 1 {
		t.Fatalf("history = %s, %v", res.Body, err)
	}
	var titles []string
	for _, i := range got.History[0].Items {
		titles = append(titles, i.Kind+":"+i.Title+":"+i.Reference)
	}
	if want := "song:A inventada: bible:Salmo 23:Salmo 23 announcement:Ensaio:"; strings.Join(titles, " ") != want {
		t.Errorf("items = %q", titles)
	}
	for _, private := range []string{"segredo", "texto do aviso"} {
		if strings.Contains(res.Body.String(), private) {
			t.Errorf("history has %q", private)
		}
	}
}

type failingHistory struct{ history.Store }

func (failingHistory) AddHistory(context.Context, history.Entry, string) error {
	return errors.New("down")
}

// A database that fails must not stop the screens.
func TestHistoryFailureDoesNotFailAMove(t *testing.T) {
	s, shown := newHistoryServer(t, func(db history.Store) history.Store { return failingHistory{db} })
	id := s.service(t)
	s.put(t, id, 1, "!Ensaio|um\n\ndois")
	s.send("PUT", "/v1/services/current", `{"id":"`+id+`"}`, nil)
	if got := s.move(t, "next"); got.Text != "um" {
		t.Fatalf("next = %+v", got)
	}
	if err := shown.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryRefused(t *testing.T) {
	s, _ := newHistoryServer(t)
	id := s.service(t)
	path := "/v1/services/" + id + "/copy"
	const body = `{"title":"Outro","date":"2026-01-11"}`
	anonymous := s
	anonymous.cookie = nil
	expect(t, anonymous.send("GET", "/v1/history", "", nil), 401, `"unauthorized"`)
	expect(t, anonymous.send("POST", path, body, nil), 401, `"unauthorized"`)
	expect(t, s.send("POST", path, body, map[string]string{"Sec-Fetch-Site": "cross-site"}), 403, `"cross_origin"`)
	expect(t, s.send("POST", path, body, map[string]string{"Content-Type": "text/plain"}), 415, "")
	for _, r := range []struct{ method, path, allow string }{
		{"POST", "/v1/history", "GET, HEAD"},
		{"GET", path, "POST"},
	} {
		res := s.send(r.method, r.path, "", nil)
		expect(t, res, 405, `"method_not_allowed"`)
		if got := res.Header().Get("Allow"); got != r.allow {
			t.Errorf("%s %s: Allow = %q", r.method, r.path, got)
		}
	}
	for _, q := range []string{"limit=0", "limit=101", "offset=-1", "offset=x"} {
		expect(t, s.send("GET", "/v1/history?"+q, "", nil), 400, `"invalid_`)
	}
	expect(t, s.send("POST", "/v1/services/x/copy", body, nil), 404, `"not_found"`)
	expect(t, s.send("POST", path, `{"title":"a"}`, nil), 400, `"invalid_body"`)
	expect(t, s.send("POST", path, `{"title":" ","date":"2026-01-11"}`, nil), 400, `"invalid_title"`)
	expect(t, s.send("POST", path, `{"title":"a","date":"11/01/2026"}`, nil), 400, `"invalid_date"`)
	res := s.send("POST", path, body, nil)
	expect(t, res, 201, `"title":"Outro","date":"2026-01-11","version":1`)
	if loc := res.Header().Get("Location"); !strings.HasPrefix(loc, "/v1/services/") || strings.HasSuffix(loc, id) {
		t.Errorf("Location = %q", loc)
	}
}
