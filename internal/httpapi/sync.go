package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/history"
	"github.com/pfsantosdasilva/live-service-screen/internal/replica"
)

const (
	snapshotReadTimeout = 10 * time.Second
	// Room for the largest snapshot on a slow line.
	snapshotWriteTimeout = 30 * time.Second
)

// Replica reads the library for a church laptop; *store.Store has it.
type Replica interface {
	ReplicaETag(ctx context.Context) (string, error)
	ReplicaSnapshot(ctx context.Context, maxBytes int) (replica.Snapshot, string, error)
}

// syncRoutes adds what a church laptop uses, for whoever has the token: the
// snapshot of the library, and where to send what it showed without internet.
func (d Deps) syncRoutes(mux *http.ServeMux) {
	if d.Replica != nil {
		mux.Handle("GET "+replica.Path, noStore(d.requireToken(d.snapshot())))
		mux.Handle(replica.Path, noStore(methodNotAllowed("GET, HEAD")))
	}
	if d.History != nil {
		mux.Handle("POST "+history.SyncPath, noStore(d.requireToken(d.receiveHistory)))
		mux.Handle(history.SyncPath, noStore(methodNotAllowed("POST")))
	}
}

// receiveHistory logs counts only: titles are not for the log.
func (d Deps) receiveHistory(w http.ResponseWriter, r *http.Request) {
	const shape = `{"entries": [...]} with at most 200 entries`
	var batch history.Batch
	if !readJSONUpTo(w, r, &batch, shape, history.MaxBatchBytes) {
		return
	}
	if len(batch.Entries) > history.MaxBatch {
		writeInvalidBody(w, shape)
		return
	}
	receipt, err := d.History.Receive(r.Context(), batch.Entries)
	if err != nil {
		d.internalError(w, r, "receiving history", err)
		return
	}
	d.Logger.InfoContext(r.Context(), "history received", "stored", receipt.Stored, "known", receipt.Known,
		"ignored", receipt.Ignored, "request_id", requestID(r.Context()))
	writeJSON(w, http.StatusOK, receipt)
}

// requireToken compares digests, which have one length, so that the time taken
// says nothing about the token.
func (d Deps) requireToken(next http.HandlerFunc) http.HandlerFunc {
	want := sha256.Sum256([]byte(d.SyncToken))
	return func(w http.ResponseWriter, r *http.Request) {
		token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		got := sha256.Sum256([]byte(token))
		if subtle.ConstantTimeCompare(got[:], want[:]) != 1 || !bearer {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, http.StatusUnauthorized, "unauthorized", "A valid sync token is required")
			return
		}
		next(w, r)
	}
}

func (d Deps) snapshot() http.HandlerFunc {
	// One at a time: each holds the whole library in memory.
	building := make(chan struct{}, 1)
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), snapshotReadTimeout)
		defer cancel()
		etag, err := d.Replica.ReplicaETag(ctx)
		if err != nil {
			d.internalError(w, r, "tagging the snapshot", err)
			return
		}
		// A proxy that compresses may have marked the tag as weak.
		if strings.TrimPrefix(r.Header.Get("If-None-Match"), "W/") == etag {
			w.Header().Set("ETag", etag)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		select {
		case building <- struct{}{}:
			defer func() { <-building }()
		default:
			retryAfter(w, 5*time.Second)
			writeError(w, http.StatusServiceUnavailable, "busy", "Server is busy, try again")
			return
		}

		snapshot, etag, err := d.Replica.ReplicaSnapshot(ctx, replica.MaxSize)
		var body []byte
		if err == nil {
			body, err = replica.Encode(snapshot, replica.MaxSize)
		}
		switch {
		case errors.Is(err, replica.ErrTooLarge):
			d.internalError(w, r, "building the snapshot (the library passes the size limit)", err)
			return
		case err != nil:
			d.internalError(w, r, "building the snapshot", err)
			return
		}
		h := w.Header()
		h.Set("Content-Type", "application/json")
		h.Set("Content-Length", strconv.Itoa(len(body)))
		h.Set("ETag", etag)
		// The deadline stays on the connection, so it is not reused.
		h.Set("Connection", "close")
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(snapshotWriteTimeout))
		// An error here means the laptop is gone; it will ask again.
		_, _ = w.Write(body)
	}
}
