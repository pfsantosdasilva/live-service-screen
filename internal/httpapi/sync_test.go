package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pfsantosdasilva/live-service-screen/internal/replica"
)

var testSyncToken = strings.Repeat("x", 32)

// oneSnapshot waits in ReplicaSnapshot while hold is open.
type oneSnapshot struct {
	entered, hold chan struct{}
}

func (o oneSnapshot) ReplicaETag(context.Context) (string, error) { return `"tag"`, nil }

func (o oneSnapshot) ReplicaSnapshot(context.Context, int) (replica.Snapshot, string, error) {
	if o.hold != nil {
		o.entered <- struct{}{}
		<-o.hold
	}
	return replica.Snapshot{Songs: []replica.Song{{ID: "a", Lyrics: "<b>"}}}, `"tag"`, nil
}

func fetch(h http.Handler, method string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), method, replica.Path, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	return res
}

func TestSnapshotRoute(t *testing.T) {
	h := New(Deps{Logger: slog.New(slog.DiscardHandler), Replica: oneSnapshot{}, SyncToken: testSyncToken})
	auth := "Bearer " + testSyncToken
	tests := []struct {
		name   string
		method string
		header map[string]string
		status int
	}{
		{name: "no token", status: http.StatusUnauthorized},
		{name: "wrong token", header: map[string]string{"Authorization": auth + "x"}, status: http.StatusUnauthorized},
		{name: "token without the scheme", header: map[string]string{"Authorization": testSyncToken}, status: http.StatusUnauthorized},
		{name: "right token", header: map[string]string{"Authorization": auth}, status: http.StatusOK},
		{name: "same tag", header: map[string]string{"Authorization": auth, "If-None-Match": `"tag"`}, status: http.StatusNotModified},
		{name: "same tag, marked weak", header: map[string]string{"Authorization": auth, "If-None-Match": `W/"tag"`}, status: http.StatusNotModified},
		{name: "old tag", header: map[string]string{"Authorization": auth, "If-None-Match": `"old"`}, status: http.StatusOK},
		{name: "change refused", method: http.MethodPost, header: map[string]string{"Authorization": auth}, status: http.StatusMethodNotAllowed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.method == "" {
				tt.method = http.MethodGet
			}
			res := fetch(h, tt.method, tt.header)
			if res.Code != tt.status || res.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status = %d, headers %v", res.Code, res.Header())
			}
			if tt.status != http.StatusOK {
				return
			}
			var got replica.Snapshot
			if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil || got.Songs[0].Lyrics != "<b>" {
				t.Fatalf("body = %s, %v", res.Body, err)
			}
			if res.Header().Get("ETag") != `"tag"` {
				t.Fatalf("ETag = %q", res.Header().Get("ETag"))
			}
		})
	}
}

func TestSnapshotRouteAbsent(t *testing.T) {
	h := New(Deps{Logger: slog.New(slog.DiscardHandler), Replica: oneSnapshot{}})
	if res := fetch(h, http.MethodGet, map[string]string{"Authorization": "Bearer "}); res.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 with no token set", res.Code)
	}
}

func TestSnapshotOneAtATime(t *testing.T) {
	slow := oneSnapshot{entered: make(chan struct{}), hold: make(chan struct{})}
	h := New(Deps{Logger: slog.New(slog.DiscardHandler), Replica: slow, SyncToken: testSyncToken})
	header := map[string]string{"Authorization": "Bearer " + testSyncToken}
	first := make(chan int)
	go func() { first <- fetch(h, http.MethodGet, header).Code }()
	<-slow.entered
	res := fetch(h, http.MethodGet, header)
	if res.Code != http.StatusServiceUnavailable || res.Header().Get("Retry-After") == "" {
		t.Fatalf("second = %d, %v", res.Code, res.Header())
	}
	close(slow.hold)
	if code := <-first; code != http.StatusOK {
		t.Fatalf("first = %d", code)
	}
}

func TestReadOnlyLibrary(t *testing.T) {
	s := newServiceServer(t)
	song, service := s.song(t, "Música de exemplo", "Linha de exemplo"), s.service(t)
	d := s.deps
	d.ReadOnlyLibrary = true
	s.Handler = New(d)

	for _, c := range []struct {
		method, path string
		status       int
	}{
		{"POST", "/v1/songs", http.StatusConflict},
		{"PUT", "/v1/songs/" + song, http.StatusConflict},
		{"DELETE", "/v1/songs/" + song, http.StatusConflict},
		{"POST", "/v1/services", http.StatusConflict},
		{"PUT", "/v1/services/" + service, http.StatusConflict},
		{"DELETE", "/v1/services/" + service, http.StatusConflict},
		{"POST", "/v1/services/" + service + "/copy", http.StatusConflict},
		{"GET", "/v1/songs/" + song, http.StatusOK},
		{"GET", "/v1/services", http.StatusOK},
		{"GET", "/v1/control", http.StatusOK},
	} {
		res := s.send(c.method, c.path, `{}`, nil)
		if res.Code != c.status || (c.status == http.StatusConflict && !strings.Contains(res.Body.String(), `"local_read_only"`)) {
			t.Errorf("%s %s = %d %s", c.method, c.path, res.Code, res.Body)
		}
	}
	if res := s.send("PUT", "/v1/services/current", `{"id":"`+service+`"}`, nil); res.Code != http.StatusNoContent {
		t.Errorf("choosing the current service = %d %s", res.Code, res.Body)
	}
	s.cookie = nil
	if res := s.send("DELETE", "/v1/songs/"+song, "", nil); res.Code != http.StatusUnauthorized {
		t.Errorf("without a session = %d, want 401", res.Code)
	}
}
