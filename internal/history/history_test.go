package history

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/control"
)

type fakeStore struct {
	mu      sync.Mutex
	entries []Entry
	keep    []string
	fail    bool
	gate    chan struct{} // if set, a write waits for it or for its context
}

func (f *fakeStore) AddHistory(ctx context.Context, e Entry, keepFrom string) error {
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return errors.New("down")
	}
	f.entries, f.keep = append(f.entries, e), append(f.keep, keepFrom)
	return nil
}

func (f *fakeStore) AddHistoryBatch(_ context.Context, entries []Entry, _ string) (int, error) {
	return len(entries), nil
}

func (f *fakeStore) ListHistory(context.Context, int, int) ([]Service, error) { return nil, nil }

type logBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func newRecorder(store Store) (*Recorder, *logBuffer) {
	logs := &logBuffer{}
	return New(context.Background(), store, slog.New(slog.NewTextHandler(logs, nil))), logs
}

func shown(item string, at time.Time) control.Shown {
	return control.Shown{Service: "s", Item: control.Item{ID: item}, At: at}
}

func closeIn(t *testing.T, r *Recorder, d time.Duration) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	return r.Close(ctx)
}

// Sao Paulo is three hours behind UTC.
func TestDayIsTheChurchDay(t *testing.T) {
	f := &fakeStore{}
	r, _ := newRecorder(f)
	r.Record(shown("a", time.Date(2026, 1, 5, 2, 59, 59, 0, time.UTC)))
	r.Record(shown("a", time.Date(2026, 1, 5, 3, 0, 0, 0, time.UTC)))
	if err := closeIn(t, r, time.Second); err != nil {
		t.Fatal(err)
	}
	var days []string
	for _, e := range f.entries {
		days = append(days, e.Day)
	}
	if !slices.Equal(days, []string{"2026-01-04", "2026-01-05"}) {
		t.Errorf("days = %v", days)
	}
	if !slices.Equal(f.keep, []string{"2024-01-04", "2024-01-05"}) {
		t.Errorf("keep from %v", f.keep)
	}
}

func TestSlowStoreDoesNotBlockAndCloseWritesTheQueue(t *testing.T) {
	f := &fakeStore{gate: make(chan struct{})}
	r, logs := newRecorder(f)
	start := time.Now()
	for range queueSize + 3 {
		r.Record(shown("a", time.Now()))
	}
	if time.Since(start) > time.Second {
		t.Fatal("Record waited for the store")
	}
	if !strings.Contains(logs.String(), "history entry lost") {
		t.Error("a full queue was not logged")
	}
	close(f.gate)
	if err := closeIn(t, r, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	// The queue, and the entry the writer may have taken from it before it filled.
	if n := len(f.entries); n < queueSize || n > queueSize+1 {
		t.Errorf("%d written", n)
	}
	r.Record(shown("late", time.Now())) // no panic
	if err := closeIn(t, r, time.Second); err != nil {
		t.Errorf("second Close: %v", err)
	}
}

func TestCloseHasADeadline(t *testing.T) {
	r, _ := newRecorder(&fakeStore{gate: make(chan struct{})})
	r.Record(shown("a", time.Now()))
	r.Record(shown("b", time.Now()))
	if err := closeIn(t, r, 20*time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close = %v", err)
	}
	select {
	case <-r.done:
	case <-time.After(2 * time.Second):
		t.Fatal("the writer did not stop")
	}
}

func TestFailureIsLogged(t *testing.T) {
	r, logs := newRecorder(&fakeStore{fail: true})
	r.Record(shown("a", time.Now()))
	if err := closeIn(t, r, time.Second); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), "recording history failed") {
		t.Errorf("log = %s", logs.String())
	}
}
