package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/control"
	"github.com/pfsantosdasilva/live-service-screen/internal/live"
)

// controlRoutes adds /v1/control.
func (d Deps) controlRoutes(mux *http.ServeMux) {
	mux.Handle("GET /v1/control", noStore(d.requireSession(d.showControl)))
	mux.Handle("/v1/control", noStore(methodNotAllowed("GET, HEAD")))
	for action, h := range map[string]http.HandlerFunc{
		"next": d.next, "previous": d.previous, "goto": d.goTo, "blank": d.blank,
	} {
		path := "/v1/control/" + action
		mux.Handle("POST "+path, noStore(sameOrigin(d.requireSession(h))))
		mux.Handle(path, noStore(methodNotAllowed("POST")))
	}
}

func (d Deps) showControl(w http.ResponseWriter, r *http.Request) {
	state, order, err := d.Control.View(r.Context())
	if err != nil {
		d.internalError(w, r, "reading the order", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		State live.State    `json:"state"`
		Order control.Order `json:"order"`
	}{state, order})
}

// The fields are pointers because a missing one must not count as zero.

func (d Deps) next(w http.ResponseWriter, r *http.Request) {
	d.step(w, r, "next", d.Control.Next)
}

func (d Deps) previous(w http.ResponseWriter, r *http.Request) {
	d.step(w, r, "previous", d.Control.Previous)
}

func (d Deps) step(w http.ResponseWriter, r *http.Request, action string,
	move func(context.Context, int64) (live.State, error),
) {
	const shape = `{"version": N}`
	var body struct {
		Version *int64 `json:"version"`
	}
	if !readJSON(w, r, &body, shape) {
		return
	}
	if body.Version == nil {
		writeInvalidBody(w, shape)
		return
	}
	state, err := move(r.Context(), *body.Version)
	d.changed(w, r, action, *body.Version, state, err)
}

func (d Deps) goTo(w http.ResponseWriter, r *http.Request) {
	const shape = `{"version": N, "item": "...", "slide": N}`
	var body struct {
		Version *int64  `json:"version"`
		Item    *string `json:"item"`
		Slide   *int    `json:"slide"`
	}
	if !readJSON(w, r, &body, shape) {
		return
	}
	if body.Version == nil || body.Item == nil || body.Slide == nil {
		writeInvalidBody(w, shape)
		return
	}
	state, err := d.Control.GoTo(r.Context(), *body.Version, *body.Item, *body.Slide)
	d.changed(w, r, "goto", *body.Version, state, err)
}

func (d Deps) blank(w http.ResponseWriter, r *http.Request) {
	const shape = `{"version": N, "blank": true or false}`
	var body struct {
		Version *int64 `json:"version"`
		Blank   *bool  `json:"blank"`
	}
	if !readJSON(w, r, &body, shape) {
		return
	}
	if body.Version == nil || body.Blank == nil {
		writeInvalidBody(w, shape)
		return
	}
	state, err := d.Control.Blank(r.Context(), *body.Version, *body.Blank)
	action := "unblank"
	if *body.Blank {
		action = "blank"
	}
	d.changed(w, r, action, *body.Version, state, err)
}

// changed answers a request to change the screens, and logs what it changed.
func (d Deps) changed(w http.ResponseWriter, r *http.Request, action string, seen int64, state live.State, err error) {
	ctx := r.Context()
	switch {
	case err == nil:
		if state.Version != seen {
			d.Logger.InfoContext(ctx, "screens changed", "request_id", requestID(ctx), "account", account(ctx),
				"action", action, "item", state.Item, "slide", state.Slide, "version", state.Version)
		}
		writeJSON(w, http.StatusOK, map[string]live.State{"state": state})
	case errors.Is(err, live.ErrStale):
		// With the current state, so that the phone needs no other request.
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": map[string]string{"code": "stale_version", "message": "The screens changed, try again"},
			"state": state,
		})
	case errors.Is(err, control.ErrSlideNotFound):
		writeError(w, http.StatusUnprocessableEntity, "slide_not_found", "The order has no such slide")
	case errors.Is(err, live.ErrUnavailable):
		d.Logger.ErrorContext(ctx, "changing the screens failed",
			"request_id", requestID(ctx), "action", action, "error", err)
		retryAfter(w, time.Second)
		writeError(w, http.StatusServiceUnavailable, "unavailable", "The screens cannot be changed now, try again")
	default:
		d.internalError(w, r, "changing the screens", err)
	}
}
