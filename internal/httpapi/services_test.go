package httpapi

import (
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/pfsantosdasilva/live-service-screen/internal/bible"
	"github.com/pfsantosdasilva/live-service-screen/internal/control"
	"github.com/pfsantosdasilva/live-service-screen/internal/library"
	"github.com/pfsantosdasilva/live-service-screen/internal/live"
	"github.com/pfsantosdasilva/live-service-screen/internal/store"
	"github.com/pfsantosdasilva/live-service-screen/internal/worship"
)

func newServiceServer(t *testing.T) controlServer {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "services.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	kv := &switchKV{}
	hub := live.NewHub(kv, slog.New(slog.DiscardHandler))
	planner := worship.New(db)
	var deps Deps
	h, logs := sessionServer(t, func(d *Deps) {
		d.Songs, d.Services = library.New(db), planner
		d.Control = control.New(hub, planner.Orders())
		deps = *d
	})
	cookie := sessionCookie(t, do(h, call{method: "POST", body: loginBody}))
	return controlServer{Handler: h, hub: hub, kv: kv, cookie: cookie, logs: logs.String, deps: deps}
}

type serviceAnswer struct {
	ID    string
	Items []struct {
		ID           string
		Kind         string
		SongID       string `json:"song_id"`
		Reference    string
		Announcement *worship.Announcement
		Title        string
		Slides       int
		PublicDomain *bool `json:"public_domain"`
	}
}

func (s controlServer) song(t *testing.T, title, lyrics string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"title": title, "author": "Autoria inventada", "source": "fonte inventada", "lyrics": lyrics, "public_domain": true,
	})
	res := s.send("POST", "/v1/songs", string(body), nil)
	expect(t, res, 201, `"id":`)
	var got struct{ ID string }
	if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got.ID
}

func (s controlServer) service(t *testing.T) string {
	t.Helper()
	res := s.send("POST", "/v1/services", `{"title":"Culto","date":"2026-01-04"}`, nil)
	expect(t, res, 201, `"current":false,"items":[]`)
	var got serviceAnswer
	if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if loc := res.Header().Get("Location"); loc != "/v1/services/"+got.ID {
		t.Fatalf("Location = %q", loc)
	}
	return got.ID
}

// put replaces the items of a service; an entry is "song" or "item:song". A
// song written "@João 3:16" is a passage, and one written "!Ensaio|sábado" an
// announcement.
func (s controlServer) put(t *testing.T, id string, version int, entries ...string) serviceAnswer {
	t.Helper()
	items := []string{}
	for _, e := range entries {
		item, song, kept := strings.Cut(e, ":")
		// A passage has a colon of its own.
		if !kept || strings.HasPrefix(e, "@") || strings.HasPrefix(e, "!") {
			item, song = "", e
		}
		field, value := "song_id", any(song)
		if passage, ok := strings.CutPrefix(song, "@"); ok {
			field, value = "reference", passage
		}
		if words, ok := strings.CutPrefix(song, "!"); ok {
			title, text, _ := strings.Cut(words, "|")
			field, value = "announcement", worship.Announcement{Title: title, Text: text}
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, `{"id":"`+item+`","`+field+`":`+string(encoded)+`}`)
	}
	res := s.send("PUT", "/v1/services/"+id, `{"version":`+strconv.Itoa(version)+
		`,"title":"Culto","date":"2026-01-04","items":[`+strings.Join(items, ",")+`]}`, nil)
	expect(t, res, 200, `"version":`+strconv.Itoa(version+1))
	var got serviceAnswer
	if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

// move asks for a step and returns the state it leaves.
func (s controlServer) move(t *testing.T, action string) live.State {
	t.Helper()
	expect(t, s.send("POST", "/v1/control/"+action, s.body(`{"version":V}`), nil), 200, `"state"`)
	return s.hub.Current()
}

func (s controlServer) check(t *testing.T, action, item string, slide int, text string) {
	t.Helper()
	got := s.move(t, action)
	if got.Item != item || got.Slide != slide || got.Text != text {
		t.Fatalf("%s = %s/%d %q, want %s/%d %q", action, got.Item, got.Slide, got.Text, item, slide, text)
	}
}

func TestRunAServiceAfterReorder(t *testing.T) {
	s := newServiceServer(t)
	a, b := s.song(t, "A inventada", "a um\n\na dois"), s.song(t, "B inventada", "b um")
	id := s.service(t)
	before := s.put(t, id, 1, a, b, a)
	x, y, z := before.Items[0].ID, before.Items[1].ID, before.Items[2].ID

	// Nothing chosen yet: nothing to show, and nothing moves.
	expect(t, s.send("GET", "/v1/control", "", nil), 200, `"order":{"service":"","items":[]}`)
	if got := s.move(t, "next"); got.Version != 0 {
		t.Fatalf("next with no service = %+v", got)
	}
	if res := s.send("PUT", "/v1/services/current", `{"id":"`+id+`"}`, nil); res.Code != 204 {
		t.Fatalf("choose = %d %s", res.Code, res.Body)
	}
	after := s.put(t, id, 2, y+":"+b, x+":"+a, z+":"+a)
	if after.Items[0].ID != y || after.Items[1].ID != x || after.Items[2].ID != z || after.Items[1].Slides != 2 {
		t.Fatalf("items = %+v", after.Items)
	}
	expect(t, s.send("GET", "/v1/services/"+id, "", nil), 200, `"current":true`)
	expect(t, s.send("GET", "/v1/control", "", nil), 200, `"order":{"service":"`+id+`","items":[{"id":"`+y+`"`)

	for _, want := range []struct {
		item  string
		slide int
		text  string
	}{{y, 0, "b um"}, {x, 0, "a um"}, {x, 1, "a dois"}, {z, 0, "a um"}, {z, 1, "a dois"}, {z, 1, "a dois"}} {
		s.check(t, "next", want.item, want.slide, want.text)
	}
	s.check(t, "previous", z, 0, "a um")
}

func TestServiceChangesWhileOnScreen(t *testing.T) {
	s := newServiceServer(t)
	a, b := s.song(t, "A inventada", "a um\n\na dois\n\na três"), s.song(t, "B inventada", "b um")
	id := s.service(t)
	first := s.put(t, id, 1, a, b)
	x, y := first.Items[0].ID, first.Items[1].ID
	s.send("PUT", "/v1/services/current", `{"id":"`+id+`"}`, nil)
	for range 3 {
		s.move(t, "next")
	}

	// The slide on screen no longer exists.
	expect(t, s.send("PUT", "/v1/songs/"+a, `{"version":1,"title":"A","author":"b","source":"c","lyrics":"curta","public_domain":true}`, nil), 200, "")
	s.check(t, "next", y, 0, "b um")
	s.check(t, "previous", x, 0, "curta")

	// The item on screen was removed: the order is entered again.
	s.put(t, id, 2, y+":"+b)
	expect(t, s.send("POST", "/v1/control/goto", s.body(`{"version":V,"item":"`+x+`","slide":0}`), nil),
		422, `"slide_not_found"`)
	s.check(t, "previous", y, 0, "b um")
	s.put(t, id, 3, a)
	if got := s.move(t, "next"); got.Text != "curta" {
		t.Fatalf("after removal next = %+v", got)
	}

	// An empty service: nothing moves.
	s.put(t, id, 4)
	for _, action := range []string{"next", "previous"} {
		if got := s.move(t, action); got.Text != "curta" {
			t.Fatalf("%s on an empty service = %+v", action, got)
		}
	}
	expect(t, s.send("GET", "/v1/control", "", nil), 200, `"items":[]`)

	// Another service chosen mid-way.
	other := s.service(t)
	z := s.put(t, other, 1, b).Items[0].ID
	s.send("PUT", "/v1/services/current", `{"id":"`+other+`"}`, nil)
	s.check(t, "next", z, 0, "b um")

	// The current one deleted: no service again, and the screen stays.
	if res := s.send("DELETE", "/v1/services/"+other, "", nil); res.Code != 204 {
		t.Fatalf("DELETE = %d", res.Code)
	}
	expect(t, s.send("GET", "/v1/control", "", nil), 200, `"order":{"service":"","items":[]}`)
	if got := s.move(t, "next"); got.Text != "b um" {
		t.Fatalf("next = %+v", got)
	}
}

func TestServicesRefused(t *testing.T) {
	s := newServiceServer(t)
	song := s.song(t, "A inventada", "um")
	id := s.service(t)
	s.put(t, id, 1, song)
	path := "/v1/services/" + id
	anonymous := s
	anonymous.cookie = nil
	for _, r := range []struct{ method, path, body string }{
		{"GET", "/v1/services", ""},
		{"GET", path, ""},
		{"POST", "/v1/services", `{"title":"a","date":"2026-01-04"}`},
		{"PUT", path, `{"version":2,"title":"a","date":"2026-01-04","items":[]}`},
		{"DELETE", path, ""},
		{"PUT", "/v1/services/current", `{"id":"` + id + `"}`},
	} {
		expect(t, anonymous.send(r.method, r.path, r.body, nil), 401, `"unauthorized"`)
		if r.method != "GET" {
			expect(t, s.send(r.method, r.path, r.body, map[string]string{"Sec-Fetch-Site": "cross-site"}),
				403, `"cross_origin"`)
		}
	}
	expect(t, s.send("GET", path, "", nil), 200, `"version":2`)
	expect(t, s.send("GET", "/v1/services", "", nil), 200, `"current":false}],"more":false}`)

	for _, r := range []struct{ method, path, allow string }{
		{"DELETE", "/v1/services", "GET, HEAD, POST"},
		{"POST", path, "GET, HEAD, PUT, DELETE"},
		{"GET", "/v1/services/current", "PUT"},
		{"POST", "/v1/services/current", "PUT"},
		{"DELETE", "/v1/services/current", "PUT"},
		{"PATCH", "/v1/services/current", "PUT"},
	} {
		res := s.send(r.method, r.path, "", nil)
		expect(t, res, 405, `"method_not_allowed"`)
		if got := res.Header().Get("Allow"); got != r.allow {
			t.Errorf("%s %s: Allow = %q", r.method, r.path, got)
		}
	}

	expect(t, s.send("GET", "/v1/services/x", "", nil), 404, `"not_found"`)
	expect(t, s.send("DELETE", "/v1/services/x", "", nil), 404, `"not_found"`)
	expect(t, s.send("PUT", "/v1/services/x", `{"version":1,"title":"a","date":"2026-01-04","items":[]}`, nil),
		404, `"not_found"`)
	expect(t, s.send("PUT", "/v1/services/current", `{"id":"x"}`, nil), 404, `"not_found"`)
	expect(t, s.send("PUT", path, `{"version":1,"title":"a","date":"2026-01-04","items":[]}`, nil), 409,
		`"service":{"id":"`+id+`"`)
	expect(t, s.send("DELETE", "/v1/songs/"+song, "", nil), 409, `"code":"song_in_use"`)

	for _, q := range []string{"limit=0", "limit=101", "offset=-1"} {
		expect(t, s.send("GET", "/v1/services?"+q, "", nil), 400, `"invalid_`)
	}
	for _, body := range []string{`{}`, `{"title":"a"}`, `{"title":"a","date":"2026-01-04","x":1}`} {
		expect(t, s.send("POST", "/v1/services", body, nil), 400, `"invalid_body"`)
	}
	for _, date := range []string{"", "2026-02-30", "04/01/2026", "2026-1-4", "2026-01-04T00:00:00Z"} {
		expect(t, s.send("POST", "/v1/services", `{"title":"a","date":"`+date+`"}`, nil), 400, `"invalid_date"`)
	}
	for _, title := range []string{" ", strings.Repeat("a", library.MaxTitleLen+1)} {
		expect(t, s.send("POST", "/v1/services", `{"title":"`+title+`","date":"2026-01-04"}`, nil), 400,
			`"invalid_title"`)
	}
	put := func(items string) string {
		return `{"version":2,"title":"a","date":"2026-01-04","items":` + items + `}`
	}
	expect(t, s.send("PUT", path, put("null"), nil), 400, `"invalid_body"`)
	expect(t, s.send("PUT", path, put(`[{"song_id":"`+song+`"},{"song_id":"x"}]`), nil), 400,
		`"code":"invalid_items","message":"Items name an unknown song at position 2"`)
	expect(t, s.send("PUT", path, put(`[{"id":"x","song_id":"`+song+`"}]`), nil), 400, `unknown id at position 1`)

	// MaxItems fit in a body longer than the 4 KiB of the other routes.
	item := `{"id":"","song_id":"` + song + `"}`
	many := func(n int) string { return "[" + strings.Repeat(item+",", n-1) + item + "]" }
	expect(t, s.send("PUT", path, put(many(worship.MaxItems+1)), nil), 400, `"invalid_items"`)
	expect(t, s.send("PUT", path, put(many(worship.MaxItems)), nil), 200, `"version":3`)

	if strings.Contains(s.logs(), "Culto") {
		t.Error("log has a title")
	}
}

func TestRunAMixedOrder(t *testing.T) {
	s := newServiceServer(t)
	song := s.song(t, "A inventada", "a um")
	id := s.service(t)
	first := s.put(t, id, 1, song, "@joao 3:16", "@Sl 23")
	x, y, z := first.Items[0].ID, first.Items[1].ID, first.Items[2].ID
	if got := first.Items[1]; got.Kind != "bible" || got.Reference != "João 3:16" || got.Title != "João 3:16" ||
		got.SongID != "" || got.Slides != 1 || first.Items[2].Reference != "Salmo 23" || first.Items[2].Slides != 6 {
		t.Fatalf("items = %+v", first.Items)
	}
	after := s.put(t, id, 2, y+":@João 3:16", x+":"+song, z+":@Salmo 23")
	if after.Items[0].ID != y || after.Items[1].ID != x || after.Items[2].ID != z {
		t.Fatalf("ids changed: %+v", after.Items)
	}
	s.send("PUT", "/v1/services/current", `{"id":"`+id+`"}`, nil)

	verse := s.move(t, "next")
	if verse.Item != y || verse.Label != "João 3:16 · Bíblia Livre" || !strings.HasPrefix(verse.Text, "Porque Deus amou") {
		t.Fatalf("first slide = %+v", verse)
	}
	s.check(t, "next", x, 0, "a um")
	if got := s.move(t, "next"); got.Item != z || got.Label != "Salmo 23:1 · Bíblia Livre" {
		t.Fatalf("third = %+v", got)
	}
	s.check(t, "previous", x, 0, "a um")
	s.check(t, "previous", y, 0, verse.Text)
}

func TestPassagesRefused(t *testing.T) {
	s := newServiceServer(t)
	id := s.service(t)
	path := "/v1/services/" + id
	put := func(item string) string {
		return `{"version":1,"title":"a","date":"2026-01-04","items":[` + item + `]}`
	}
	for _, item := range []string{`{}`, `{"song_id":"x","reference":"João 3:16"}`, `{"id":"","reference":""}`} {
		expect(t, s.send("PUT", path, put(item), nil), 400,
			`"code":"invalid_items","message":"Items need one of song_id, reference or announcement at position 1"`)
	}
	expect(t, s.send("PUT", path, put(`{"reference":"João 99"}`), nil), 400,
		`"code":"invalid_reference","message":"Reference names a chapter the book does not have at position 1"`)
	expect(t, s.send("PUT", path, put(`{"reference":"Sl 119"}`), nil), 400, `choose a range`)
	long := strings.Repeat("a", bible.MaxReferenceLen+1)
	expect(t, s.send("PUT", path, put(`{"reference":"`+long+`"}`), nil), 400, `"invalid_reference"`)

	const preview = "/v1/bible/preview"
	expect(t, s.send("POST", preview, `{"reference":"jo 3.16"}`, nil), 200,
		`{"reference":"João 3:16","slides":[{"text":"Porque Deus amou`)
	for _, ref := range []string{"", "Joaquim 1", long} {
		expect(t, s.send("POST", preview, `{"reference":"`+ref+`"}`, nil), 400, `"invalid_reference"`)
	}
	expect(t, s.send("POST", preview, `{}`, nil), 400, `"invalid_body"`)
	expect(t, s.send("GET", preview, "", nil), 405, `"method_not_allowed"`)
	expect(t, s.send("POST", preview, `{"reference":"Sl 23"}`, map[string]string{"Sec-Fetch-Site": "cross-site"}),
		403, `"cross_origin"`)
	anonymous := s
	anonymous.cookie = nil
	expect(t, anonymous.send("POST", preview, `{"reference":"Sl 23"}`, nil), 401, `"unauthorized"`)

	// Nothing was saved, and a full order of passages fits the body.
	expect(t, s.send("GET", path, "", nil), 200, `"version":1,`)
	many := strings.Repeat(`{"id":"","reference":"1 Tessalonicenses 5:16-18"},`, worship.MaxItems)
	expect(t, s.send("PUT", path, put(strings.TrimSuffix(many, ",")), nil), 200, `"version":2`)
}

func TestRunAnOrderWithAnAnnouncement(t *testing.T) {
	s := newServiceServer(t)
	song := s.song(t, "A inventada", "a um")
	id := s.service(t)
	first := s.put(t, id, 1, song, "@joao 3:16", "!Ensaio|sábado\n\nàs 19h")
	x, y, z := first.Items[0].ID, first.Items[1].ID, first.Items[2].ID
	got := first.Items[2]
	if got.Kind != "announcement" || got.Title != "Ensaio" || got.Slides != 2 || got.SongID+got.Reference != "" ||
		got.Announcement == nil || *got.Announcement != (worship.Announcement{Title: "Ensaio", Text: "sábado\n\nàs 19h"}) {
		t.Fatalf("announcement = %+v", got)
	}
	// Reordered and reworded, under the same ids.
	after := s.put(t, id, 2, z+":!Ensaio geral|sábado\n\nàs 20h", x+":"+song, y+":@João 3:16")
	if after.Items[0].ID != z || after.Items[0].Title != "Ensaio geral" || after.Items[1].ID != x {
		t.Fatalf("items = %+v", after.Items)
	}
	s.send("PUT", "/v1/services/current", `{"id":"`+id+`"}`, nil)
	expect(t, s.send("GET", "/v1/control", "", nil), 200, `{"id":"`+z+`","title":"Ensaio geral","slides":[{"text":"sábado"`)

	s.check(t, "next", z, 0, "sábado")
	s.check(t, "next", z, 1, "às 20h")
	s.check(t, "next", x, 0, "a um")
	if got := s.move(t, "next"); got.Item != y || got.Label != "João 3:16 · Bíblia Livre" {
		t.Fatalf("passage = %+v", got)
	}
	s.check(t, "previous", x, 0, "a um")
	s.check(t, "previous", z, 1, "às 20h")
	if got := s.hub.Current(); got.Label != "" {
		t.Errorf("label = %q", got.Label)
	}
	if strings.Contains(s.logs(), "Ensaio") {
		t.Error("log has a title")
	}
}

func TestAnnouncementsRefused(t *testing.T) {
	s := newServiceServer(t)
	song := s.song(t, "A inventada", "um")
	id := s.service(t)
	path := "/v1/services/" + id
	kept := s.put(t, id, 1, "!a|b").Items[0].ID
	put := func(items string) string {
		return `{"version":2,"title":"a","date":"2026-01-04","items":[` + items + `]}`
	}
	const words = `"announcement":{"title":"a","text":"b"}`
	for _, item := range []string{`{"song_id":"x",` + words + `}`, `{"reference":"Sl 23",` + words + `}`, `{"announcement":null}`} {
		expect(t, s.send("PUT", path, put(item), nil), 400, `need one of song_id, reference or announcement at position 1`)
	}
	for body, message := range map[string]string{
		`{}`:                             "Announcement title is empty",
		`{"title":"a"}`:                  "Announcement text is empty",
		`{"title":" ","text":"b"}`:       "Announcement title is empty",
		`{"title":"a","text":" \n "}`:    "Announcement text is empty",
		`{"title":"a\tb","text":"b"}`:    "Announcement title has characters that are not allowed",
		`{"title":"a","text":"b\u0000"}`: "Announcement text is refused: its words have control characters",
		`{"title":"a","text":"` + strings.Repeat("a ", 1001) + `"}`: "Announcement text is longer than 2000 bytes",
	} {
		expect(t, s.send("PUT", path, put(`{`+words+`},{"announcement":`+body+`}`), nil), 400,
			`"code":"invalid_announcement","message":"`+message+` at position 2"`)
	}
	expect(t, s.send("PUT", path, put(`{"announcement":{"title":"a","text":"b","x":1}}`), nil), 400, `"invalid_body"`)
	expect(t, s.send("PUT", path, put(`{"id":"`+kept+`","song_id":"`+song+`"}`), nil), 400,
		`"message":"Items change the kind of an id at position 1"`)

	const preview = "/v1/songs/preview"
	expect(t, s.send("POST", preview, `{"lyrics":"Final\n10","announcement":true}`, nil), 200,
		`{"slides":[{"text":"Final\n10","label":""}]}`)
	expect(t, s.send("POST", preview, `{"lyrics":"","announcement":true}`, nil), 400,
		`"code":"invalid_announcement","message":"Announcement text is empty"`)
	anonymous := s
	anonymous.cookie = nil
	expect(t, anonymous.send("POST", preview, `{"lyrics":"a","announcement":true}`, nil), 401, `"unauthorized"`)
	expect(t, anonymous.send("PUT", path, put(`{`+words+`}`), nil), 401, `"unauthorized"`)

	// Nothing was saved. A full order at the limits fits the body, even with
	// every byte escaped, and a longer body is refused.
	expect(t, s.send("GET", path, "", nil), 200, `"version":2,`)
	escaped := func(n int) string { return strings.Repeat(`\u0061`, n) }
	text := strings.Repeat(escaped(199)+`\n`, 9) + escaped(200)
	item := `{"id":"","announcement":{"title":"` + escaped(library.MaxTitleLen) + `","text":"` + text + `"}}`
	many := strings.TrimSuffix(strings.Repeat(item+",", worship.MaxItems), ",")
	expect(t, s.send("PUT", path, put(many), nil), 200, `"version":3`)
	expect(t, s.send("PUT", path, put(many+strings.Repeat(" ", maxServiceBody)), nil), 413, `"body_too_large"`)
}
