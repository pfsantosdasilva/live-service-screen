package upstream

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/history"
	"github.com/pfsantosdasilva/live-service-screen/internal/httpapi"
	"github.com/pfsantosdasilva/live-service-screen/internal/store"
)

func openDB(t *testing.T, path string) *store.Store {
	t.Helper()
	db, err := store.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// showHere adds an item to the history of the laptop.
func showHere(t *testing.T, db *store.Store, at time.Time, item int) {
	t.Helper()
	zone, _ := time.LoadLocation("America/Sao_Paulo")
	day := at.In(zone).Format(time.DateOnly)
	err := db.AddHistory(t.Context(), history.Entry{
		Day: day, ServiceID: "service", ServiceTitle: "Culto", ServiceDate: day,
		ItemID: fmt.Sprint(item), Kind: "announcement", Title: "Aviso", ShownAt: at,
	}, at.AddDate(-2, 0, 0).Format(time.DateOnly))
	if err != nil {
		t.Fatal(err)
	}
}

// receiver is an online server. While lose is set it stores what it is sent and
// the answer does not arrive.
type receiver struct {
	url      string
	lose     atomic.Bool
	requests atomic.Int32
	history  *history.Recorder
}

func newReceiver(t *testing.T) *receiver {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	r := &receiver{history: history.New(t.Context(), openDB(t, filepath.Join(t.TempDir(), "online.db")), log)}
	t.Cleanup(func() { _ = r.history.Close(context.Background()) })
	h := httpapi.New(httpapi.Deps{Logger: log, History: r.history, SyncToken: testToken})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.requests.Add(1)
		if r.lose.Load() {
			h.ServeHTTP(httptest.NewRecorder(), req)
			panic(http.ErrAbortHandler)
		}
		h.ServeHTTP(w, req)
	}))
	t.Cleanup(srv.Close)
	r.url = srv.URL
	return r
}

func (r *receiver) items(t *testing.T) int {
	t.Helper()
	list, _, err := r.history.List(t.Context(), 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, s := range list {
		n += len(s.Items)
	}
	return n
}

func TestSendHistory(t *testing.T) {
	online := newReceiver(t)
	path := filepath.Join(t.TempDir(), "laptop.db")
	db := openDB(t, path)
	client := func() *Client {
		c := newClient(online.url, &screen{}, &memory{})
		c.o.History = db
		return c
	}
	c := client()
	send := func(wantMore bool, wantRequests int32, wantItems int) {
		t.Helper()
		more, err := c.sendHistory(t.Context())
		if err != nil || more != wantMore {
			t.Fatalf("sendHistory = %v, %v", more, err)
		}
		if r, n := online.requests.Load(), online.items(t); r != wantRequests || n != wantItems {
			t.Fatalf("%d requests and %d items, want %d and %d", r, n, wantRequests, wantItems)
		}
	}
	send(false, 0, 0) // nothing to send

	now := time.Now()
	showHere(t, db, now, 1)
	online.lose.Store(true)
	if _, err := c.sendHistory(t.Context()); err == nil {
		t.Fatal("no error when the answer is lost")
	}
	if online.items(t) != 1 {
		t.Fatal("the server did not store it")
	}
	online.lose.Store(false)
	lost := online.requests.Load() // the transport may have tried more than once
	send(false, lost+1, 1)         // sent again, stored once
	send(false, lost+1, 1)         // and not a third time

	// A restart keeps the place.
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = openDB(t, path)
	c = client()
	send(false, lost+1, 1)

	for i := range history.MaxBatch + 5 {
		showHere(t, db, now, i+2)
	}
	send(true, lost+2, history.MaxBatch+1)
	send(false, lost+3, history.MaxBatch+6)

	// Retention removes every row, the last one sent too: what comes after is
	// still sent.
	showHere(t, db, now.AddDate(3, 0, 0), 1)
	entries, _, err := db.UnsentHistory(t.Context(), 10)
	if err != nil || len(entries) != 1 {
		t.Fatalf("unsent = %v, %v", entries, err)
	}
}

func TestSendHistoryNotCounted(t *testing.T) {
	answer := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}
	for name, tt := range map[string]struct {
		handler http.HandlerFunc
		want    string
	}{
		"refused":        {answer(400, ""), "400"},
		"no route":       {answer(404, ""), "SYNC_TOKEN"},
		"redirect":       {http.RedirectHandler("/elsewhere", http.StatusFound).ServeHTTP, "redirected"},
		"a page":         {answer(200, "<html>"), "reading the answer"},
		"not a receipt":  {answer(200, "{}"), "does not account"},
		"server failing": {answer(500, ""), "500"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(tt.handler)
			defer srv.Close()
			db := openDB(t, filepath.Join(t.TempDir(), "laptop.db"))
			showHere(t, db, time.Now(), 1)
			c := newClient(srv.URL, &screen{}, &memory{})
			c.o.History = db
			if _, err := c.sendHistory(t.Context()); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want one with %q", err, tt.want)
			}
			if entries, _, err := db.UnsentHistory(t.Context(), 10); err != nil || len(entries) != 1 {
				t.Fatalf("unsent = %v, %v", entries, err)
			}
		})
	}
}

func TestHistoryLoopRefused(t *testing.T) {
	var requests atomic.Int32
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		if requests.Add(1) == 3 {
			cancel()
		}
	}))
	defer srv.Close()
	db := openDB(t, filepath.Join(t.TempDir(), "laptop.db"))
	showHere(t, db, time.Now(), 1)
	var logs strings.Builder
	c := New(Options{
		URL: srv.URL, Token: testToken, History: db, HistoryInterval: 10 * time.Millisecond,
		Logger: slog.New(slog.NewTextHandler(&logs, nil)),
	})
	started := time.Now()
	c.historyLoop(ctx)
	// Twice and four times the interval between the three.
	if waited := time.Since(started); waited < 60*time.Millisecond {
		t.Errorf("three requests in %v: no backoff", waited)
	}
	if n := strings.Count(logs.String(), "history: not sent"); n != 1 {
		t.Errorf("logged %d times: %s", n, logs.String())
	}
}
