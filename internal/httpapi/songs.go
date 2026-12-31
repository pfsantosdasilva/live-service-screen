package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/pfsantosdasilva/live-service-screen/internal/control"
	"github.com/pfsantosdasilva/live-service-screen/internal/library"
	"github.com/pfsantosdasilva/live-service-screen/internal/worship"
)

const (
	// Room for the longest lyrics and names with every byte written as a
	// six-byte JSON escape.
	maxSongBody = 128 << 10

	defaultSongs = 50
	maxSongs     = 100
)

// songRoutes adds /v1/songs. Reading needs a login too: the lyrics of a song
// that is not confirmed as public domain may be copyrighted.
func (d Deps) songRoutes(mux *http.ServeMux) {
	read := func(pattern string, h http.HandlerFunc) {
		mux.Handle(pattern, noStore(d.requireSession(h)))
	}
	change := func(pattern string, h http.HandlerFunc) {
		mux.Handle(pattern, noStore(sameOrigin(d.requireSession(h))))
	}
	refuse := func(pattern, allow string) {
		mux.Handle(pattern, noStore(methodNotAllowed(allow)))
	}
	read("GET /v1/songs", d.listSongs)
	change("POST /v1/songs", d.editsLibrary(d.createSong))
	refuse("/v1/songs", "GET, HEAD, POST")
	read("GET /v1/songs/{id}", d.showSong)
	change("PUT /v1/songs/{id}", d.editsLibrary(d.updateSong))
	change("DELETE /v1/songs/{id}", d.editsLibrary(d.deleteSong))
	refuse("/v1/songs/{id}", "GET, HEAD, PUT, DELETE")
	change("POST /v1/songs/preview", d.previewSong)
	// One by one: without a method, this path and "GET /v1/songs/{id}" would
	// be ambiguous to the mux.
	for _, method := range []string{"GET", "PUT", "DELETE", "PATCH"} {
		refuse(method+" /v1/songs/preview", "POST")
	}
}

type songBody struct {
	ID           string          `json:"id"`
	Title        string          `json:"title"`
	Author       string          `json:"author"`
	Translator   string          `json:"translator"`
	Source       string          `json:"source"`
	Lyrics       string          `json:"lyrics"`
	PublicDomain bool            `json:"public_domain"`
	Version      int64           `json:"version"`
	UpdatedAt    time.Time       `json:"updated_at"`
	Slides       []control.Slide `json:"slides"`
}

func newSongBody(s library.Song, slides []control.Slide) songBody {
	return songBody{
		s.ID, s.Title, s.Author, s.Translator, s.Source, s.Lyrics, s.PublicDomain, s.Version, s.UpdatedAt, slides,
	}
}

func (d Deps) listSongs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, offset := defaultSongs, 0
	var err error
	if v := q.Get("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil || limit < 1 || limit > maxSongs {
			writeError(w, http.StatusBadRequest, "invalid_limit", "limit must be a number from 1 to 100")
			return
		}
	}
	if v := q.Get("offset"); v != "" {
		if offset, err = strconv.Atoi(v); err != nil || offset < 0 {
			writeError(w, http.StatusBadRequest, "invalid_offset", "offset must be a number, zero or more")
			return
		}
	}
	songs, more, err := d.Songs.Search(r.Context(), q.Get("q"), limit, offset)
	if err != nil {
		d.songError(w, r, "searching songs", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Songs []library.Summary `json:"songs"`
		More  bool              `json:"more"`
	}{songs, more})
}

func (d Deps) showSong(w http.ResponseWriter, r *http.Request) {
	song, slides, err := d.Songs.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		d.songError(w, r, "reading a song", err)
		return
	}
	writeJSON(w, http.StatusOK, newSongBody(song, slides))
}

// songFields is the song in a request. What is absent of the optional fields
// is empty: a song is not confirmed unless the request says so.
type songFields struct {
	Title        *string `json:"title"`
	Author       *string `json:"author"`
	Translator   string  `json:"translator"`
	Source       string  `json:"source"`
	Lyrics       *string `json:"lyrics"`
	PublicDomain bool    `json:"public_domain"`
}

func (f songFields) complete() bool { return f.Title != nil && f.Author != nil && f.Lyrics != nil }

// fields is only for a complete request.
func (f songFields) fields() library.Fields {
	return library.Fields{
		Title: *f.Title, Author: *f.Author, Translator: f.Translator, Source: f.Source,
		Lyrics: *f.Lyrics, PublicDomain: f.PublicDomain,
	}
}

func (d Deps) createSong(w http.ResponseWriter, r *http.Request) {
	const shape = `{"title": "...", "author": "...", "translator": "...", "source": "...", "lyrics": "...", "public_domain": false}`
	var body songFields
	if !readJSONUpTo(w, r, &body, shape, maxSongBody) {
		return
	}
	if !body.complete() {
		writeInvalidBody(w, shape)
		return
	}
	song, slides, err := d.Songs.Create(r.Context(), body.fields())
	if err != nil {
		d.songError(w, r, "saving a song", err)
		return
	}
	d.logSong(r, "created", song.ID)
	w.Header().Set("Location", "/v1/songs/"+song.ID)
	writeJSON(w, http.StatusCreated, newSongBody(song, slides))
}

func (d Deps) updateSong(w http.ResponseWriter, r *http.Request) {
	const shape = `{"version": N, "title": "...", "author": "...", "translator": "...", "source": "...", "lyrics": "...", "public_domain": false}`
	var body struct {
		Version *int64 `json:"version"`
		songFields
	}
	if !readJSONUpTo(w, r, &body, shape, maxSongBody) {
		return
	}
	if body.Version == nil || !body.complete() {
		writeInvalidBody(w, shape)
		return
	}
	song, slides, err := d.Songs.Update(r.Context(), r.PathValue("id"), *body.Version, body.fields())
	switch {
	case errors.Is(err, library.ErrStale):
		// With the current song, so that the editor can show what changed.
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": map[string]string{"code": "stale_version", "message": "Someone else changed this song"},
			"song":  newSongBody(song, slides),
		})
	case err != nil:
		d.songError(w, r, "saving a song", err)
	default:
		d.logSong(r, "updated", song.ID)
		writeJSON(w, http.StatusOK, newSongBody(song, slides))
	}
}

func (d Deps) deleteSong(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := d.Songs.Delete(r.Context(), id); err != nil {
		d.songError(w, r, "deleting a song", err)
		return
	}
	d.logSong(r, "deleted", id)
	w.WriteHeader(http.StatusNoContent)
}

func (d Deps) previewSong(w http.ResponseWriter, r *http.Request) {
	const shape = `{"lyrics": "..."}`
	var body struct {
		Lyrics *string `json:"lyrics"`
		// The text of an announcement is divided by its own rules and limits.
		Announcement bool `json:"announcement"`
	}
	if !readJSONUpTo(w, r, &body, shape, maxSongBody) {
		return
	}
	if body.Lyrics == nil {
		writeInvalidBody(w, shape)
		return
	}
	divide := library.Slides
	if body.Announcement {
		divide = worship.AnnouncementSlides
	}
	slides, err := divide(*body.Lyrics)
	if err != nil {
		d.songError(w, r, "dividing lyrics", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]control.Slide{"slides": slides})
}

// logSong records who changed which song, never its text.
func (d Deps) logSong(r *http.Request, action, id string) {
	ctx := r.Context()
	d.Logger.InfoContext(ctx, "song "+action, "request_id", requestID(ctx), "account", account(ctx), "song", id)
}

func (d Deps) songError(w http.ResponseWriter, r *http.Request, doing string, err error) {
	var input *library.InputError
	switch {
	case errors.As(err, &input):
		writeError(w, http.StatusBadRequest, "invalid_"+input.Field, sentence(input.Error()))
	case errors.Is(err, library.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "lyrics_too_large", "The lyrics are longer than 20 KiB")
	case errors.Is(err, library.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "Song not found")
	case errors.Is(err, library.ErrInUse):
		writeError(w, http.StatusConflict, "song_in_use", "A service uses this song: remove it from the service first")
	case errors.Is(err, library.ErrFull):
		writeError(w, http.StatusConflict, "library_full", "The library is full: delete a song first")
	default:
		d.internalError(w, r, doing, err)
	}
}

// sentence starts s with a capital, as the other error messages do.
func sentence(s string) string {
	first, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(first)) + s[size:]
}
