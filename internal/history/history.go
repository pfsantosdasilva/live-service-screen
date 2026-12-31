// Package history records what was shown in each service.
package history

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
	_ "time/tzdata" // the church day must not depend on the files of the host

	"github.com/pfsantosdasilva/live-service-screen/internal/control"
)

const (
	// Room for every item of a long service while the database is slow.
	queueSize = 64
	// storeTimeout bounds one call to the store.
	storeTimeout = 3 * time.Second
	// keepYears is how long an entry stays.
	keepYears = 2
)

var churchZone = func() *time.Location {
	zone, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		panic(err) // the zones are in the binary
	}
	return zone
}()

// Entry is one item of a service, shown on one day. It holds copies of the
// words that name them, so that it outlives the service and the song.
type Entry struct {
	Day          string    `json:"day"` // YYYY-MM-DD where the church is
	ServiceID    string    `json:"service_id"`
	ServiceTitle string    `json:"service_title"`
	ServiceDate  string    `json:"service_date"`
	ItemID       string    `json:"item_id"`
	Kind         string    `json:"kind"`
	Title        string    `json:"title"`
	SongID       string    `json:"song_id,omitempty"`
	Reference    string    `json:"reference,omitempty"`
	ShownAt      time.Time `json:"shown_at"` // the first time that day
}

// Service is what was shown of one service on one day.
type Service struct {
	Day       string `json:"day"`
	ServiceID string `json:"service_id"`
	Title     string `json:"title"`
	Date      string `json:"date"`
	Items     []Item `json:"items"` // in the order shown
}

// Item is one item that was shown.
type Item struct {
	Kind      string    `json:"kind"`
	Title     string    `json:"title"`
	SongID    string    `json:"song_id,omitempty"`
	Reference string    `json:"reference,omitempty"`
	ShownAt   time.Time `json:"shown_at"`
}

// Store keeps the history.
type Store interface {
	// AddHistory keeps the entry unless that item of that service already has
	// one for the day, and removes the days before keepFrom.
	AddHistory(ctx context.Context, e Entry, keepFrom string) error
	// AddHistoryBatch does the same for many entries, all or nothing, and
	// returns how many were new.
	AddHistoryBatch(ctx context.Context, entries []Entry, keepFrom string) (int, error)
	// ListHistory returns the newest days first.
	ListHistory(ctx context.Context, limit, offset int) ([]Service, error)
}

// Recorder writes the history behind the control, which must not wait for the
// database: one goroutine writes from a bounded queue, and what does not fit is
// logged and lost.
type Recorder struct {
	store Store
	log   *slog.Logger

	mu     sync.Mutex // guards closed and the sends on queue
	closed bool
	queue  chan Entry
	done   chan struct{}
	stop   context.CancelFunc // abandons what is left to write
}

// New returns a Recorder. Close it to write what is queued: ending ctx does not
// stop the writes, which must still happen during a shutdown.
func New(ctx context.Context, store Store, log *slog.Logger) *Recorder {
	ctx, stop := context.WithCancel(context.WithoutCancel(ctx))
	r := &Recorder{store: store, log: log, queue: make(chan Entry, queueSize), done: make(chan struct{}), stop: stop}
	go r.write(ctx)
	return r
}

// Record queues an item that was put on the screens. It never blocks.
func (r *Recorder) Record(s control.Shown) {
	e := Entry{
		Day:       s.At.In(churchZone).Format(time.DateOnly),
		ServiceID: s.Service, ServiceTitle: s.ServiceTitle, ServiceDate: s.ServiceDate,
		ItemID: s.Item.ID, Kind: s.Item.Kind, Title: s.Item.Title,
		SongID: s.Item.SongID, Reference: s.Item.Reference, ShownAt: s.At.UTC(),
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		select {
		case r.queue <- e:
			return
		default:
		}
	}
	r.log.Warn("history entry lost: not accepting more", "service", e.ServiceID, "item", e.ItemID)
}

func (r *Recorder) write(ctx context.Context) {
	defer close(r.done)
	for e := range r.queue {
		if ctx.Err() != nil {
			r.log.Error("history entries lost at shutdown", "count", len(r.queue)+1)
			return
		}
		if err := r.add(ctx, e); err != nil {
			r.log.Error("recording history failed", "service", e.ServiceID, "item", e.ItemID, "error", err)
		}
	}
}

func (r *Recorder) add(ctx context.Context, e Entry) error {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	return r.store.AddHistory(ctx, e, keepFrom(e.ShownAt))
}

// Close stops taking entries and writes the queued ones, until ctx is done.
func (r *Recorder) Close(ctx context.Context) error {
	r.mu.Lock()
	if !r.closed {
		r.closed = true
		close(r.queue)
	}
	r.mu.Unlock()
	defer r.stop()
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return errors.Join(errors.New("history: not all was written"), ctx.Err())
	}
}

// List returns what was shown of up to limit services, and whether there are
// more after them.
func (r *Recorder) List(ctx context.Context, limit, offset int) ([]Service, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	list, err := r.store.ListHistory(ctx, limit+1, offset)
	if err != nil {
		return nil, false, fmt.Errorf("history: listing: %w", err)
	}
	if len(list) > limit {
		return list[:limit], true, nil
	}
	return list, false, nil
}
