package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/bible"
	"github.com/pfsantosdasilva/live-service-screen/internal/control"
	"github.com/pfsantosdasilva/live-service-screen/internal/library"
	"github.com/pfsantosdasilva/live-service-screen/internal/worship"
)

const (
	// Room for a title and MaxItems announcements at their longest, with every
	// byte written as a six-byte JSON escape (about 660 KiB).
	maxServiceBody = 1 << 20

	defaultServices = 50
	maxServicePage  = 100
)

// serviceRoutes adds /v1/services and the preview of a passage for them.
func (d Deps) serviceRoutes(mux *http.ServeMux) {
	read := func(pattern string, h http.HandlerFunc) {
		mux.Handle(pattern, noStore(d.requireSession(h)))
	}
	change := func(pattern string, h http.HandlerFunc) {
		mux.Handle(pattern, noStore(sameOrigin(d.requireSession(h))))
	}
	refuse := func(pattern, allow string) {
		mux.Handle(pattern, noStore(methodNotAllowed(allow)))
	}
	read("GET /v1/services", d.listServices)
	change("POST /v1/services", d.editsLibrary(d.createService))
	refuse("/v1/services", "GET, HEAD, POST")
	read("GET /v1/services/{id}", d.showService)
	change("PUT /v1/services/{id}", d.editsLibrary(d.updateService))
	change("DELETE /v1/services/{id}", d.editsLibrary(d.deleteService))
	refuse("/v1/services/{id}", "GET, HEAD, PUT, DELETE")
	change("POST /v1/services/{id}/copy", d.editsLibrary(d.copyService))
	refuse("/v1/services/{id}/copy", "POST")
	change("POST /v1/bible/preview", d.previewPassage)
	refuse("/v1/bible/preview", "POST")
	change("PUT /v1/services/current", d.chooseService)
	// One by one, as for /v1/songs/preview.
	for _, method := range []string{"GET", "POST", "DELETE", "PATCH"} {
		refuse(method+" /v1/services/current", "PUT")
	}
}

type serviceBody struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	Date      string     `json:"date"`
	Version   int64      `json:"version"`
	UpdatedAt time.Time  `json:"updated_at"`
	Current   bool       `json:"current"`
	Items     []itemBody `json:"items"`
}

type itemBody struct {
	ID           string                `json:"id"`
	Kind         string                `json:"kind"`
	SongID       string                `json:"song_id,omitempty"`
	Reference    string                `json:"reference,omitempty"`
	Announcement *worship.Announcement `json:"announcement,omitempty"`
	Photo        string                `json:"photo,omitempty"`   // id of a photo
	Caption      string                `json:"caption,omitempty"` // of a photo
	Title        string                `json:"title"`
	Slides       int                   `json:"slides"`
	// Of a song only. False means that the screens leave the item out.
	PublicDomain *bool `json:"public_domain,omitempty"`
}

func newServiceBody(s worship.Service) serviceBody {
	items := make([]itemBody, 0, len(s.Items))
	for _, i := range s.Items {
		item := itemBody{ID: i.ID, Kind: i.Kind, SongID: i.SongID, Reference: i.Reference, Title: i.Title, Slides: len(i.Slides),
			Photo: i.PhotoID, Caption: i.Caption}
		if i.Kind == worship.KindSong {
			item.PublicDomain = &i.PublicDomain
		}
		if i.Kind == worship.KindAnnouncement {
			item.Announcement = &worship.Announcement{Title: i.Title, Text: i.Text}
		}
		items = append(items, item)
	}
	return serviceBody{s.ID, s.Title, s.Date, s.Version, s.UpdatedAt, s.Current, items}
}

// page reads limit and offset of a list, or answers and returns false.
func page(w http.ResponseWriter, r *http.Request) (limit, offset int, ok bool) {
	q := r.URL.Query()
	limit = defaultServices
	var err error
	if v := q.Get("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil || limit < 1 || limit > maxServicePage {
			writeError(w, http.StatusBadRequest, "invalid_limit", "limit must be a number from 1 to 100")
			return 0, 0, false
		}
	}
	if v := q.Get("offset"); v != "" {
		if offset, err = strconv.Atoi(v); err != nil || offset < 0 {
			writeError(w, http.StatusBadRequest, "invalid_offset", "offset must be a number, zero or more")
			return 0, 0, false
		}
	}
	return limit, offset, true
}

func (d Deps) listServices(w http.ResponseWriter, r *http.Request) {
	limit, offset, ok := page(w, r)
	if !ok {
		return
	}
	list, more, err := d.Services.List(r.Context(), limit, offset)
	if err != nil {
		d.serviceError(w, r, "listing services", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Services []worship.Summary `json:"services"`
		More     bool              `json:"more"`
	}{list, more})
}

func (d Deps) showService(w http.ResponseWriter, r *http.Request) {
	s, err := d.Services.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		d.serviceError(w, r, "reading a service", err)
		return
	}
	writeJSON(w, http.StatusOK, newServiceBody(s))
}

func (d Deps) createService(w http.ResponseWriter, r *http.Request) {
	const shape = `{"title": "...", "date": "YYYY-MM-DD"}`
	var body struct {
		Title *string `json:"title"`
		Date  *string `json:"date"`
	}
	if !readJSON(w, r, &body, shape) {
		return
	}
	if body.Title == nil || body.Date == nil {
		writeInvalidBody(w, shape)
		return
	}
	s, err := d.Services.Create(r.Context(), *body.Title, *body.Date)
	if err != nil {
		d.serviceError(w, r, "saving a service", err)
		return
	}
	d.logService(r, "created", s.ID)
	w.Header().Set("Location", "/v1/services/"+s.ID)
	writeJSON(w, http.StatusCreated, newServiceBody(s))
}

func (d Deps) copyService(w http.ResponseWriter, r *http.Request) {
	const shape = `{"title": "...", "date": "YYYY-MM-DD"}`
	var body struct {
		Title *string `json:"title"`
		Date  *string `json:"date"`
	}
	if !readJSON(w, r, &body, shape) {
		return
	}
	if body.Title == nil || body.Date == nil {
		writeInvalidBody(w, shape)
		return
	}
	s, err := d.Services.Copy(r.Context(), r.PathValue("id"), *body.Title, *body.Date)
	if err != nil {
		d.serviceError(w, r, "copying a service", err)
		return
	}
	d.logService(r, "copied", s.ID)
	w.Header().Set("Location", "/v1/services/"+s.ID)
	writeJSON(w, http.StatusCreated, newServiceBody(s))
}

func (d Deps) updateService(w http.ResponseWriter, r *http.Request) {
	const shape = `{"version": N, "title": "...", "date": "YYYY-MM-DD", "items": [{"id": "...", "song_id": "..."}, {"reference": "..."}, {"announcement": {"title": "...", "text": "..."}}]}`
	var body struct {
		Version *int64  `json:"version"`
		Title   *string `json:"title"`
		Date    *string `json:"date"`
		Items   *[]struct {
			ID           string                `json:"id"` // empty for a new item
			SongID       string                `json:"song_id"`
			Reference    string                `json:"reference"`
			Announcement *worship.Announcement `json:"announcement"`
		} `json:"items"`
	}
	if !readJSONUpTo(w, r, &body, shape, maxServiceBody) {
		return
	}
	if body.Version == nil || body.Title == nil || body.Date == nil || body.Items == nil {
		writeInvalidBody(w, shape)
		return
	}
	entries := make([]worship.Entry, len(*body.Items))
	for i, item := range *body.Items {
		entries[i] = worship.Entry{ID: item.ID, SongID: item.SongID, Reference: item.Reference, Announcement: item.Announcement}
	}
	s, err := d.Services.Update(r.Context(), r.PathValue("id"), *body.Version, *body.Title, *body.Date, entries)
	switch {
	case errors.Is(err, worship.ErrStale):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   map[string]string{"code": "stale_version", "message": "Someone else changed this service"},
			"service": newServiceBody(s),
		})
	case err != nil:
		d.serviceError(w, r, "saving a service", err)
	default:
		d.sweepPhotos(r)
		d.logService(r, "updated", s.ID)
		writeJSON(w, http.StatusOK, newServiceBody(s))
	}
}

func (d Deps) deleteService(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := d.Services.Delete(r.Context(), id); err != nil {
		d.serviceError(w, r, "deleting a service", err)
		return
	}
	d.sweepPhotos(r)
	d.logService(r, "deleted", id)
	w.WriteHeader(http.StatusNoContent)
}

func (d Deps) chooseService(w http.ResponseWriter, r *http.Request) {
	const shape = `{"id": "..."}`
	var body struct {
		ID *string `json:"id"`
	}
	if !readJSON(w, r, &body, shape) {
		return
	}
	if body.ID == nil {
		writeInvalidBody(w, shape)
		return
	}
	if err := d.Services.Choose(r.Context(), *body.ID); err != nil {
		d.serviceError(w, r, "choosing a service", err)
		return
	}
	d.logService(r, "chosen", *body.ID)
	w.WriteHeader(http.StatusNoContent)
}

// previewPassage shows the slides of a passage without saving it.
func (d Deps) previewPassage(w http.ResponseWriter, r *http.Request) {
	const shape = `{"reference": "..."}`
	var body struct {
		Reference *string `json:"reference"`
	}
	if !readJSON(w, r, &body, shape) {
		return
	}
	if body.Reference == nil {
		writeInvalidBody(w, shape)
		return
	}
	ref, slides, err := bible.Passage(*body.Reference)
	if err != nil {
		d.serviceError(w, r, "reading a passage", passageError(err))
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Reference string          `json:"reference"`
		Slides    []control.Slide `json:"slides"`
	}{ref.String(), slides})
}

// passageError turns a refusal of the reader into the error of the field.
func passageError(err error) error {
	if reason := bible.Reason(err); reason != "" {
		return &library.InputError{Field: "reference", Reason: reason}
	}
	return err
}

// logService records who changed which service, never its title.
func (d Deps) logService(r *http.Request, action, id string) {
	ctx := r.Context()
	d.Logger.InfoContext(ctx, "service "+action, "request_id", requestID(ctx), "account", account(ctx), "service", id)
}

func (d Deps) serviceError(w http.ResponseWriter, r *http.Request, doing string, err error) {
	var input *library.InputError
	switch {
	case errors.As(err, &input):
		writeError(w, http.StatusBadRequest, "invalid_"+input.Field, sentence(input.Error()))
	case errors.Is(err, worship.ErrNotPublicDomain):
		writeError(w, http.StatusBadRequest, "song_not_public_domain",
			"A song that is not confirmed as public domain cannot be added to a service")
	case errors.Is(err, worship.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "Service not found")
	case errors.Is(err, worship.ErrFull):
		writeError(w, http.StatusConflict, "services_full", "There are too many services: delete one first")
	default:
		d.internalError(w, r, doing, err)
	}
}
