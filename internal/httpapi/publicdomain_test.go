package httpapi

import (
	"strconv"
	"strings"
	"testing"
)

// confirm sets or removes the confirmation of a song made by s.song.
func (s controlServer) confirm(t *testing.T, id string, version int, lyrics string, confirmed bool) {
	t.Helper()
	res := s.send("PUT", "/v1/songs/"+id, `{"version":`+strconv.Itoa(version)+
		`,"title":"Inventada","author":"Autoria inventada","translator":"Tradução inventada",`+
		`"source":"fonte inventada","lyrics":"`+lyrics+`","public_domain":`+strconv.FormatBool(confirmed)+`}`, nil)
	expect(t, res, 200, `"public_domain":`+strconv.FormatBool(confirmed))
}

func TestSongConfirmation(t *testing.T) {
	s := newSongServer(t)
	for body, code := range map[string]string{
		`{"title":"a","author":"","source":"s","lyrics":"l","public_domain":true}`:            "invalid_author",
		`{"title":"a","author":"b","lyrics":"l","public_domain":true}`:                        "invalid_source",
		`{"title":"a","author":"b","lyrics":"l","translator":"c\td"}`:                         "invalid_translator",
		`{"title":"a","author":"b","lyrics":"l","source":"` + strings.Repeat("x", 201) + `"}`: "invalid_source",
		`{"title":"a","author":"b","lyrics":"l","public_domain":"yes"}`:                       "invalid_body",
	} {
		expect(t, s.send("POST", "/v1/songs", body, nil), 400, `"`+code+`"`)
	}
	res := s.send("POST", "/v1/songs",
		`{"title":"a","author":"b","translator":" c ","source":"d","lyrics":"l","public_domain":true}`, nil)
	expect(t, res, 201, `"translator":"c","source":"d","lyrics":"l","public_domain":true`)
	path := res.Header().Get("Location")
	expect(t, s.send("GET", path, "", nil), 200, `"public_domain":true`)
	expect(t, s.send("GET", "/v1/songs?q=a", "", nil), 200, `"public_domain":true`)
	// PUT replaces them too: what is left out is empty and not confirmed.
	expect(t, s.send("PUT", path, `{"version":1,"title":"a","author":"b","lyrics":"l"}`, nil), 200,
		`"translator":"","source":"","lyrics":"l","public_domain":false`)
}

func TestUnconfirmedSongsStayOffTheScreens(t *testing.T) {
	s := newServiceServer(t)
	a, b := s.song(t, "A inventada", "a um"), s.song(t, "B inventada", "b um")
	s.confirm(t, b, 1, "b um", false)
	id := s.service(t)
	path := "/v1/services/" + id

	// It cannot be added.
	add := `{"version":1,"title":"Culto","date":"2026-01-04","items":[{"song_id":"` + b + `"}]}`
	expect(t, s.send("PUT", path, add, nil), 400, `"code":"song_not_public_domain"`)
	expect(t, s.send("GET", path, "", nil), 200, `"version":1,`)

	// Confirmed, it can, and a move shows it.
	s.confirm(t, b, 2, "b um", true)
	items := s.put(t, id, 1, a, b, "!Aviso|fim").Items
	x, y, z := items[0].ID, items[1].ID, items[2].ID
	if res := s.send("PUT", "/v1/services/current", `{"id":"`+id+`"}`, nil); res.Code != 204 {
		t.Fatalf("choose = %d %s", res.Code, res.Body)
	}
	s.check(t, "next", x, 0, "a um")
	s.check(t, "next", y, 0, "b um")

	// Removed while on the screen: it stays until the next move.
	s.confirm(t, b, 3, "b um", false)
	if got := s.hub.Current(); got.Text != "b um" {
		t.Fatalf("on the screen = %+v", got)
	}
	for range 4 {
		for _, action := range []string{"next", "previous", "next", "next"} {
			if got := s.move(t, action); got.Item == y || got.Text == "b um" {
				t.Fatalf("%s shows the unconfirmed song: %+v", action, got)
			}
		}
	}
	s.check(t, "previous", x, 0, "a um")
	s.check(t, "next", z, 0, "fim")
	s.check(t, "previous", x, 0, "a um")
	expect(t, s.send("POST", "/v1/control/goto", s.body(`{"version":V,"item":"`+y+`","slide":0}`), nil),
		422, `"slide_not_found"`)
	if res := s.send("GET", "/v1/control", "", nil); strings.Contains(res.Body.String(), "b um") {
		t.Fatalf("the order has the words: %s", res.Body)
	}

	// The item stays, flagged, and the service can still be edited and copied.
	got := s.put(t, id, 2, x+":"+a, y+":"+b, z+":!Aviso|fim").Items
	if len(got) != 3 || got[0].PublicDomain == nil || !*got[0].PublicDomain ||
		got[1].PublicDomain == nil || *got[1].PublicDomain || got[2].PublicDomain != nil {
		t.Fatalf("items = %+v", got)
	}
	expect(t, s.send("GET", path, "", nil), 200, `"public_domain":false`)
	expect(t, s.send("POST", path+"/copy", `{"title":"Cópia","date":"2026-01-11"}`, nil), 201, `"public_domain":false`)
	// But it is not added again, as a new item or in the place of another.
	for _, entries := range []string{
		`{"id":"` + y + `","song_id":"` + b + `"},{"song_id":"` + b + `"}`,
		`{"id":"` + x + `","song_id":"` + b + `"}`,
	} {
		expect(t, s.send("PUT", path, `{"version":3,"title":"Culto","date":"2026-01-04","items":[`+entries+`]}`, nil),
			400, `"code":"song_not_public_domain"`)
	}

	// Nothing left to show: moves change nothing.
	s.confirm(t, a, 1, "a um", false)
	s.put(t, id, 3, x+":"+a, y+":"+b)
	expect(t, s.send("GET", "/v1/control", "", nil), 200, `"items":[]`)
	before := s.hub.Current()
	for _, action := range []string{"next", "previous"} {
		if got := s.move(t, action); got != before {
			t.Fatalf("%s on an empty order = %+v", action, got)
		}
	}
}
