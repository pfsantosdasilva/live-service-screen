package httpapi

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/media"
	"github.com/pfsantosdasilva/live-service-screen/internal/worship"
)

const (
	maxPhotoBody = 4 << 20
	// A phone on a weak signal needs longer than the server's ReadTimeout.
	photoReadTimeout  = time.Minute
	photoWriteTimeout = time.Minute

	// Each upload in progress holds its body in memory; one is decoded at a
	// time.
	maxUploads = 3
	decodeWait = 2 * time.Second

	// Short, so that a deleted photo is soon gone from the phones too.
	photoCache = "private, max-age=300"

	serviceIDHeader      = "X-Service-ID"
	serviceVersionHeader = "X-Service-Version"
	// Percent-encoded, as headers carry ASCII. Not in the path or the query,
	// which are logged.
	captionHeader = "X-Photo-Caption"
)

// Media reads the photos; *media.Store is one.
type Media interface {
	Photo(id string) (io.ReadSeekCloser, time.Time, error)
}

// mediaRoutes adds the public /v1/live/media.
func (d Deps) mediaRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/live/media/{id}", d.showPhoto)
	mux.HandleFunc("/v1/live/media/{id}", methodNotAllowed("GET, HEAD"))
}

func (d Deps) showPhoto(w http.ResponseWriter, r *http.Request) {
	f, stored, err := d.Media.Photo(r.PathValue("id"))
	switch {
	case errors.Is(err, media.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "Photo not found")
		return
	case err != nil:
		d.internalError(w, r, "reading a photo", err)
		return
	}
	defer func() { _ = f.Close() }()
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("Cache-Control", photoCache)
	// A screen that stops reading must not hold the file for ever. The errors
	// are of writers without deadlines, as in tests.
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(photoWriteTimeout))
	http.ServeContent(w, r, "", stored, f)
	// Cleared for the next request on the connection, once this one is out.
	if rc.Flush() == nil {
		_ = rc.SetWriteDeadline(time.Time{})
	}
}

// photoRoutes adds /v1/control/photos.
func (d Deps) photoRoutes(mux *http.ServeMux) {
	uploads, decoding := make(chan struct{}, maxUploads), make(chan struct{}, 1)
	change := func(pattern string, h http.HandlerFunc) {
		mux.Handle(pattern, noStore(sameOrigin(d.requireSession(d.editsLibrary(h)))))
	}
	change("POST /v1/control/photos", func(w http.ResponseWriter, r *http.Request) {
		d.addPhoto(w, r, uploads, decoding)
	})
	mux.Handle("/v1/control/photos", noStore(methodNotAllowed("POST")))
	change("DELETE /v1/control/photos/{item}", d.removePhoto)
	mux.Handle("/v1/control/photos/{item}", noStore(methodNotAllowed("DELETE")))
}

func busy(w http.ResponseWriter) {
	retryAfter(w, 2*time.Second)
	writeError(w, http.StatusServiceUnavailable, "busy", "Server is busy, try again")
}

func (d Deps) addPhoto(w http.ResponseWriter, r *http.Request, uploads, decoding chan struct{}) {
	kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || (kind != "image/jpeg" && kind != "image/png") {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be image/jpeg or image/png")
		return
	}
	service := r.Header.Get(serviceIDHeader)
	version, err := strconv.ParseInt(r.Header.Get(serviceVersionHeader), 10, 64)
	if service == "" || err != nil {
		writeError(w, http.StatusBadRequest, "invalid_headers",
			serviceIDHeader+" and "+serviceVersionHeader+" must name the current service")
		return
	}
	caption, err := url.PathUnescape(r.Header.Get(captionHeader))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_caption", captionHeader+" must be percent-encoded UTF-8")
		return
	}
	// Before the body is read, so that a refused caption costs nothing.
	if caption, err = worship.CheckCaption(caption); err != nil {
		d.serviceError(w, r, "checking a caption", err)
		return
	}

	select {
	case uploads <- struct{}{}:
		defer func() { <-uploads }()
	default:
		busy(w)
		return
	}
	// The server sets the deadline of the next request anew.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(photoReadTimeout))
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPhotoBody))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "Request body is too large")
		return
	case err != nil:
		writeError(w, http.StatusBadRequest, "invalid_body", "The photo did not arrive whole")
		return
	}

	jpeg, err := reencode(r.Context(), decoding, data, kind)
	switch {
	case errors.Is(err, errBusy):
		busy(w)
		return
	case errors.Is(err, media.ErrImageTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "image_too_large",
			"The photo has too many pixels: at most 4 million, and 2560 on a side")
		return
	case errors.Is(err, media.ErrInvalidImage):
		writeError(w, http.StatusBadRequest, "invalid_image", "The body is not a valid photo of its Content-Type")
		return
	case err != nil:
		d.internalError(w, r, "reading a photo", err)
		return
	}

	s, item, err := d.Services.AddPhoto(r.Context(), service, version, caption, jpeg)
	switch {
	case errors.Is(err, worship.ErrStale):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   map[string]string{"code": "stale_version", "message": "The current service changed, try again"},
			"service": newServiceBody(s),
		})
	case errors.Is(err, worship.ErrNoCurrent):
		writeError(w, http.StatusConflict, "no_current_service", "Choose a service first")
	case errors.Is(err, media.ErrFull):
		writeError(w, http.StatusConflict, "photos_full", "There is no room for more photos: delete some first")
	case err != nil:
		d.serviceError(w, r, "adding a photo", err)
	default:
		d.logService(r, "photo added", s.ID)
		writeJSON(w, http.StatusCreated, struct {
			Item    string      `json:"item"`
			Service serviceBody `json:"service"`
		}{item, newServiceBody(s)})
	}
}

var errBusy = errors.New("busy decoding")

// reencode decodes one picture at a time.
func reencode(ctx context.Context, slot chan struct{}, data []byte, kind string) ([]byte, error) {
	wait := time.NewTimer(decodeWait)
	defer wait.Stop()
	select {
	case slot <- struct{}{}:
		defer func() { <-slot }()
	case <-wait.C:
		return nil, errBusy
	case <-ctx.Done():
		return nil, errBusy
	}
	return media.Reencode(data, kind)
}

func (d Deps) removePhoto(w http.ResponseWriter, r *http.Request) {
	item := r.PathValue("item")
	s, err := d.Services.RemovePhoto(r.Context(), item)
	if err != nil && !errors.Is(err, worship.ErrNoPhoto) {
		d.serviceError(w, r, "removing a photo", err)
		return
	}
	// Also when the item is gone already: an earlier try may have failed here.
	var screenErr error
	if d.Control != nil {
		screenErr = d.Control.Drop(context.WithoutCancel(r.Context()), item)
	}
	if err == nil {
		d.sweepPhotos(r)
		d.logService(r, "photo removed", s.ID)
	}
	switch {
	case screenErr != nil:
		d.Logger.ErrorContext(r.Context(), "blanking a removed photo failed",
			"request_id", requestID(r.Context()), "error", screenErr)
		retryAfter(w, time.Second)
		writeError(w, http.StatusServiceUnavailable, "unavailable", "The screens cannot be changed now, try again")
	case err != nil:
		writeError(w, http.StatusNotFound, "not_found", "The current service has no such photo")
	default:
		writeJSON(w, http.StatusOK, struct {
			Service serviceBody `json:"service"`
		}{newServiceBody(s)})
	}
}

// sweepPhotos removes the files that no service refers to any more. The change
// is saved by now, so a failure is only logged: the next sweep tries again.
func (d Deps) sweepPhotos(r *http.Request) {
	// Not abandoned if the phone goes away.
	if err := d.Services.SweepPhotos(context.WithoutCancel(r.Context())); err != nil {
		d.Logger.ErrorContext(r.Context(), "removing unused photos failed",
			"request_id", requestID(r.Context()), "error", err)
	}
}
