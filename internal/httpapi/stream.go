package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/live"
)

// Default stream settings.
const (
	DefaultMaxStreams         = 500
	DefaultHeartbeat          = 15 * time.Second
	DefaultStreamWriteTimeout = 5 * time.Second // shorter than the shutdown timeout
)

// How long a screen waits before it connects again.
const streamRetry = 1500 * time.Millisecond

// Live gives the states the screens show, as live.Hub.Watch does.
type Live interface {
	Watch() (states <-chan live.State, stop func())
}

// stream sends the current state and then each change as Server-Sent Events.
//
// The connections are capped in total but not per address: everyone on the
// church Wi-Fi shares one public address.
func (d Deps) stream() http.HandlerFunc {
	var open atomic.Int64
	return func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		head := func() {
			h.Set("Content-Type", "text/event-stream")
			h.Set("Cache-Control", "no-store, no-transform")
			h.Set("X-Accel-Buffering", "no")
		}
		// The GET pattern matches HEAD too, which must not stay open.
		if r.Method == http.MethodHead {
			head()
			return
		}
		defer open.Add(-1)
		if open.Add(1) > int64(d.MaxStreams) {
			h.Set("Retry-After", "5")
			writeError(w, http.StatusServiceUnavailable, "too_many_streams", "Too many screens are connected")
			return
		}
		states, stop := d.Live.Watch()
		defer stop()

		head()
		// The write deadlines stay on the connection, so it is not reused.
		h.Set("Connection", "close")
		rc := http.NewResponseController(w)
		// A deadline per write drops a screen that stopped reading.
		send := func(format string, args ...any) bool {
			if rc.SetWriteDeadline(time.Now().Add(d.StreamWriteTimeout)) != nil {
				return false
			}
			if _, err := fmt.Fprintf(w, format, args...); err != nil {
				return false
			}
			return rc.Flush() == nil
		}
		// The last one covers the end of the response, written after return.
		defer func() { _ = rc.SetWriteDeadline(time.Now().Add(d.StreamWriteTimeout)) }()

		if !send("retry: %d\n\n", streamRetry.Milliseconds()) {
			return
		}
		heartbeat := time.NewTicker(d.Heartbeat)
		defer heartbeat.Stop()
		for {
			select {
			case s := <-states:
				data, err := json.Marshal(s)
				if err != nil || !send("event: state\nid: %d\ndata: %s\n\n", s.Version, data) {
					return
				}
			case <-heartbeat.C:
				// It keeps proxies from closing a quiet stream. An event, not a
				// comment, so that the pages can tell a dead connection.
				if !send("event: ping\ndata: {}\n\n") {
					return
				}
			case <-r.Context().Done():
				return
			case <-d.Closing:
				return
			}
		}
	}
}
