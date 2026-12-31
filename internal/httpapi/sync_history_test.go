package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/history"
	"github.com/pfsantosdasilva/live-service-screen/internal/store"
)

func newReceiver(t *testing.T, token string) (http.Handler, *history.Recorder, func() string) {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var logs strings.Builder
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	shown := history.New(t.Context(), db, log)
	t.Cleanup(func() { _ = shown.Close(context.Background()) })
	return New(Deps{Logger: log, History: shown, SyncToken: token}), shown, logs.String
}

func post(h http.Handler, method, body string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), method, history.SyncPath, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+testSyncToken)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	return res
}

// entry is a valid one, shown at the time at, with one thing changed.
func entry(at time.Time, item string, change func(*history.Entry)) history.Entry {
	zone, _ := time.LoadLocation("America/Sao_Paulo")
	day := at.In(zone).Format(time.DateOnly)
	e := history.Entry{
		Day: day, ServiceID: "service", ServiceTitle: "Culto", ServiceDate: day,
		ItemID: item, Kind: "song", Title: "segredo " + item, SongID: "song", ShownAt: at,
	}
	if change != nil {
		change(&e)
	}
	return e
}

func batch(t *testing.T, entries ...history.Entry) string {
	t.Helper()
	data, err := json.Marshal(history.Batch{Entries: entries})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestReceiveHistoryRefused(t *testing.T) {
	h, _, _ := newReceiver(t, testSyncToken)
	one := batch(t, entry(time.Now(), "a", nil))
	many := make([]history.Entry, history.MaxBatch+1)
	tests := []struct {
		name   string
		method string
		body   string
		header map[string]string
		status int
	}{
		{name: "no token", body: one, header: map[string]string{"Authorization": ""}, status: 401},
		{name: "wrong token", body: one, header: map[string]string{"Authorization": "Bearer " + testSyncToken + "x"}, status: 401},
		{name: "reading", method: http.MethodGet, status: 405},
		{name: "not JSON", body: "nonsense", status: 400},
		{name: "cut", body: one[:len(one)-3], status: 400},
		{name: "unknown field", body: `{"entries":[],"more":1}`, status: 400},
		{name: "unknown field of an entry", body: `{"entries":[{"lyrics":"x"}]}`, status: 400},
		{name: "two objects", body: one + one, status: 400},
		{name: "too many", body: batch(t, many...), status: 400},
		{name: "too large", body: `{"entries":[{"title":"` + strings.Repeat("x", history.MaxBatchBytes) + `"}]}`, status: 413},
		{name: "not said to be JSON", body: one, header: map[string]string{"Content-Type": "text/plain"}, status: 415},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.method == "" {
				tt.method = http.MethodPost
			}
			res := post(h, tt.method, tt.body, tt.header)
			if res.Code != tt.status || res.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status = %d %s", res.Code, res.Body)
			}
		})
	}
}

func TestReceiveHistoryAbsent(t *testing.T) {
	h, _, _ := newReceiver(t, "")
	if res := post(h, http.MethodPost, `{"entries":[]}`, map[string]string{"Authorization": "Bearer "}); res.Code != 404 {
		t.Fatalf("status = %d, want 404 with no token set", res.Code)
	}
}

func TestReceiveHistory(t *testing.T) {
	h, shown, logs := newReceiver(t, testSyncToken)
	now := time.Now()
	long := strings.Repeat("x", 201)
	bad := []func(*history.Entry){
		func(e *history.Entry) { e.Day = "2026-13-01" },
		func(e *history.Entry) { e.Day = "2000-01-01" }, // not the day of shown_at
		func(e *history.Entry) { e.ShownAt = time.Time{} },
		func(e *history.Entry) { *e = entry(now.AddDate(0, 0, 30), "future", nil) },
		func(e *history.Entry) { *e = entry(now.AddDate(-2, 0, -2), "old", nil) },
		func(e *history.Entry) { e.ServiceDate = "soon" },
		func(e *history.Entry) { e.ServiceID = "" },
		func(e *history.Entry) { e.ItemID = "a b" },
		func(e *history.Entry) { e.SongID = long },
		func(e *history.Entry) { e.Kind = "film" },
		func(e *history.Entry) { e.Title = "" },
		func(e *history.Entry) { e.Title = long },
		func(e *history.Entry) { e.ServiceTitle = "a\nb" },
		func(e *history.Entry) { e.Reference = long },
	}
	entries := []history.Entry{entry(now, "a", nil), entry(now, "a", nil)}
	for _, change := range bad {
		entries = append(entries, entry(now, "bad", change))
	}
	entries = append(entries, entry(now, "b", nil)) // the bad ones do not block it

	for _, want := range []history.Receipt{
		{Stored: 2, Known: 1, Ignored: len(bad)},
		{Known: 3, Ignored: len(bad)}, // sent again
	} {
		res := post(h, http.MethodPost, batch(t, entries...), nil)
		var got history.Receipt
		if err := json.Unmarshal(res.Body.Bytes(), &got); res.Code != 200 || err != nil || got != want {
			t.Fatalf("answer = %d %s, want %+v", res.Code, res.Body, want)
		}
	}
	list, _, err := shown.List(t.Context(), 10, 0)
	if err != nil || len(list) != 1 || len(list[0].Items) != 2 {
		t.Fatalf("history = %+v, %v", list, err)
	}
	if strings.Contains(logs(), "segredo") || !strings.Contains(logs(), `"stored":2`) {
		t.Fatalf("logs = %s", logs())
	}
}
