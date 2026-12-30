package httpapi

import (
	"net/http"

	"github.com/pfsantosdasilva/live-service-screen/internal/history"
)

// historyRoutes adds /v1/history.
func (d Deps) historyRoutes(mux *http.ServeMux) {
	mux.Handle("GET /v1/history", noStore(d.requireSession(d.listHistory)))
	mux.Handle("/v1/history", noStore(methodNotAllowed("GET, HEAD")))
}

func (d Deps) listHistory(w http.ResponseWriter, r *http.Request) {
	limit, offset, ok := page(w, r)
	if !ok {
		return
	}
	list, more, err := d.History.List(r.Context(), limit, offset)
	if err != nil {
		d.internalError(w, r, "listing the history", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		History []history.Service `json:"history"`
		More    bool              `json:"more"`
	}{list, more})
}
