package httpapi

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pfsantosdasilva/live-service-screen/internal/library"
	"github.com/pfsantosdasilva/live-service-screen/internal/store"
)

func newSongServer(t *testing.T) controlServer {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "songs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	h, logs := sessionServer(t, func(d *Deps) { d.Songs = library.New(db) })
	cookie := sessionCookie(t, do(h, call{method: "POST", body: loginBody}))
	return controlServer{Handler: h, cookie: cookie, logs: logs.String}
}

const newSong = `{"title":"Hino inventado","author":"","lyrics":"Verso 1\numa linha\n\nRefrão\ncoro da graça\n\nRefrão"}`

func createSong(t *testing.T, s controlServer) string {
	t.Helper()
	res := s.send("POST", "/v1/songs", newSong, nil)
	expect(t, res, 201, `"slides":[{"text":"uma linha","label":"Verso 1"},{"text":"coro da graça","label":"Refrão"},`+
		`{"text":"coro da graça","label":"Refrão"}]`)
	var got struct{ ID string }
	if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil || got.ID == "" || len(got.ID) > 64 {
		t.Fatalf("id = %q, %v", got.ID, err)
	}
	if loc := res.Header().Get("Location"); loc != "/v1/songs/"+got.ID {
		t.Fatalf("Location = %q", loc)
	}
	return got.ID
}

func TestSongFlow(t *testing.T) {
	s := newSongServer(t)
	id := createSong(t, s)
	path := "/v1/songs/" + id

	expect(t, s.send("GET", path, "", nil), 200, `"title":"Hino inventado"`)
	expect(t, s.send("GET", "/v1/songs?q=GRACA&limit=1", "", nil), 200,
		`{"songs":[{"id":"`+id+`","title":"Hino inventado","author":"","version":1,"public_domain":false}],"more":false}`)
	expect(t, s.send("PUT", path, `{"version":1,"title":"Novo","author":"x","lyrics":"outra"}`, nil), 200, `"version":2`)
	expect(t, s.send("PUT", path, `{"version":1,"title":"Velho","author":"","lyrics":"y"}`, nil), 409,
		`"song":{"id":"`+id+`","title":"Novo"`)
	expect(t, s.send("POST", "/v1/songs/preview", `{"lyrics":"a\n\nb"}`, nil), 200,
		`{"slides":[{"text":"a","label":""},{"text":"b","label":""}]}`)
	expect(t, s.send("POST", "/v1/songs/preview", `{"lyrics":""}`, nil), 200, `{"slides":[]}`)
	if res := s.send("DELETE", path, "", nil); res.Code != 204 {
		t.Fatalf("DELETE = %d", res.Code)
	}
	expect(t, s.send("GET", path, "", nil), 404, `"not_found"`)
	expect(t, s.send("DELETE", path, "", nil), 404, `"not_found"`)
	expect(t, s.send("PUT", path, `{"version":2,"title":"a","author":"","lyrics":"b"}`, nil), 404, `"not_found"`)
	expect(t, s.send("GET", "/v1/songs", "", nil), 200, `{"songs":[],"more":false}`)

	logs := s.logs()
	for _, want := range []string{"song created", "song updated", "song deleted", `"account":"lider"`} {
		if !strings.Contains(logs, want) {
			t.Errorf("log lacks %s", want)
		}
	}
	for _, text := range []string{"graça", "outra", "Hino", "GRACA"} {
		if strings.Contains(logs, text) {
			t.Errorf("log has %q", text)
		}
	}
}

func TestSongsRefused(t *testing.T) {
	s := newSongServer(t)
	id := createSong(t, s)
	anonymous := s
	anonymous.cookie = nil
	for _, r := range []struct{ method, path, body string }{
		{"GET", "/v1/songs", ""},
		{"GET", "/v1/songs/" + id, ""},
		{"POST", "/v1/songs", newSong},
		{"PUT", "/v1/songs/" + id, `{"version":1,"title":"a","author":"","lyrics":"b"}`},
		{"DELETE", "/v1/songs/" + id, ""},
		{"POST", "/v1/songs/preview", `{"lyrics":"a"}`},
	} {
		expect(t, anonymous.send(r.method, r.path, r.body, nil), 401, `"unauthorized"`)
		if r.method != "GET" {
			expect(t, s.send(r.method, r.path, r.body, map[string]string{"Sec-Fetch-Site": "cross-site"}),
				403, `"cross_origin"`)
		}
	}
	expect(t, s.send("GET", "/v1/songs/"+id, "", nil), 200, `"version":1`)

	for _, r := range []struct{ method, path, allow string }{
		{"DELETE", "/v1/songs", "GET, HEAD, POST"},
		{"POST", "/v1/songs/" + id, "GET, HEAD, PUT, DELETE"},
		{"GET", "/v1/songs/preview", "POST"},
		{"PUT", "/v1/songs/preview", "POST"},
		{"DELETE", "/v1/songs/preview", "POST"},
		{"PATCH", "/v1/songs/preview", "POST"},
	} {
		res := s.send(r.method, r.path, "", nil)
		expect(t, res, 405, `"method_not_allowed"`)
		if got := res.Header().Get("Allow"); got != r.allow {
			t.Errorf("%s %s: Allow = %q", r.method, r.path, got)
		}
	}
}

func TestSongsBadRequests(t *testing.T) {
	s := newSongServer(t)
	for _, q := range []string{"limit=0", "limit=101", "limit=x", "offset=-1", "offset=99999999999999999999"} {
		expect(t, s.send("GET", "/v1/songs?"+q, "", nil), 400, `"invalid_`)
	}
	expect(t, s.send("GET", "/v1/songs?q="+strings.Repeat("a", library.MaxQueryLen+1), "", nil), 400, `"invalid_query"`)

	for _, body := range []string{``, `{}`, `{"title":"a","lyrics":"b"}`, `{"title":"a","author":null,"lyrics":"b"}`,
		`{"title":"a","author":"","lyrics":"b","id":"x"}`} {
		expect(t, s.send("POST", "/v1/songs", body, nil), 400, `"invalid_body"`)
	}
	expect(t, s.send("PUT", "/v1/songs/x", `{"title":"a","author":"","lyrics":"b"}`, nil), 400, `"invalid_body"`)
	expect(t, s.send("POST", "/v1/songs/preview", `{}`, nil), 400, `"invalid_body"`)
	expect(t, s.send("POST", "/v1/songs", `{"title":"","author":"","lyrics":"b"}`, nil), 400,
		`"code":"invalid_title","message":"Title is empty"`)
	expect(t, s.send("POST", "/v1/songs", `{"title":"a","author":"","lyrics":" "}`, nil), 400, `"invalid_lyrics"`)
	expect(t, s.send("POST", "/v1/songs/preview", `{"lyrics":"\u0000"}`, nil), 400, `"invalid_lyrics"`)

	// Longer than the 4 KiB of the other routes, and within the limit of this one.
	verses := func(n int) string { return strings.Repeat(`linha inventada\n`, n) }
	expect(t, s.send("POST", "/v1/songs", `{"title":"a","author":"","lyrics":"`+verses(400)+`"}`, nil), 201, "")
	// Every byte escaped, six times as long on the wire.
	escaped := strings.Repeat(strings.Repeat(`\u0061`, 127)+`\n`, 100)
	expect(t, s.send("POST", "/v1/songs/preview", `{"lyrics":"`+escaped+`"}`, nil), 200, `"slides"`)
	expect(t, s.send("POST", "/v1/songs/preview", `{"lyrics":"`+verses(1400)+`"}`, nil), 413, `"lyrics_too_large"`)
	expect(t, s.send("POST", "/v1/songs", `{"title":"a","author":"","lyrics":"`+strings.Repeat("a", maxSongBody)+`"}`, nil),
		413, `"body_too_large"`)
}
