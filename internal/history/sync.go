package history

import (
	"context"
	"fmt"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/library"
	"github.com/pfsantosdasilva/live-service-screen/internal/worship"
)

// What a church laptop sends to the online server, and what is accepted.
const (
	// SyncPath is the route that takes it.
	SyncPath = "/v1/sync/history"
	// MaxBatch is how many entries one request holds.
	MaxBatch = 200
	// MaxBatchBytes bounds its body: MaxBatch entries with the longest words
	// take less.
	MaxBatchBytes = 512 << 10
)

// Batch is the body of a request.
type Batch struct {
	Entries []Entry `json:"entries"`
}

// Receipt says what became of each entry of a batch.
type Receipt struct {
	Stored  int `json:"stored"`
	Known   int `json:"known"`   // already in the history
	Ignored int `json:"ignored"` // invalid, or older than what is kept
}

// Receive adds the entries made elsewhere that are not here yet, all in one
// transaction. One that is invalid is left out, not a reason to refuse the
// rest: the sender would offer it again for ever.
func (r *Recorder) Receive(ctx context.Context, entries []Entry) (Receipt, error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	now := time.Now()
	keepFrom := keepFrom(now)
	var good []Entry
	for _, e := range entries {
		if e.valid(now) && e.Day >= keepFrom {
			good = append(good, e)
		}
	}
	receipt := Receipt{Ignored: len(entries) - len(good)}
	if len(good) == 0 {
		return receipt, nil
	}
	stored, err := r.store.AddHistoryBatch(ctx, good, keepFrom)
	if err != nil {
		return Receipt{}, fmt.Errorf("history: receiving: %w", err)
	}
	receipt.Stored, receipt.Known = stored, len(good)-stored
	return receipt, nil
}

// keepFrom is the first day that is still kept at the time t.
func keepFrom(t time.Time) string {
	return t.In(churchZone).AddDate(-keepYears, 0, 0).Format(time.DateOnly)
}

// valid reports whether e could have been written by a Recorder, by the rules
// for the words it copies. The clock of the sender may be somewhat ahead.
func (e Entry) valid(now time.Time) bool {
	const ahead = 48 * time.Hour
	if e.ShownAt.After(now.Add(ahead)) || e.Day != e.ShownAt.In(churchZone).Format(time.DateOnly) {
		return false
	}
	if _, err := time.Parse(time.DateOnly, e.Day); err != nil {
		return false
	}
	if _, err := time.Parse(time.DateOnly, e.ServiceDate); err != nil {
		return false
	}
	switch e.Kind {
	case worship.KindSong, worship.KindBible, worship.KindAnnouncement, worship.KindPhoto:
	default:
		return false
	}
	for _, words := range []string{e.ServiceTitle, e.Title, e.Reference} {
		if tidy, err := library.OneLine("field", words); err != nil || tidy != words {
			return false
		}
	}
	return e.ServiceTitle != "" && e.Title != "" &&
		validID(e.ServiceID) && validID(e.ItemID) && (e.SongID == "" || validID(e.SongID))
}

// validID accepts what live.State takes as an id, but not an empty one.
func validID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, c := range []byte(id) {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}
